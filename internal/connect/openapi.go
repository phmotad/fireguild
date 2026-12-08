package connect

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/phmotad/fireguild/internal/tenant"
	"io"
	"mime"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"sort"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"gopkg.in/yaml.v3"
)

// KindOpenAPI: an HTTP API described by an OpenAPI 3 document. The
// operations become tools; the hub calls the API itself.
const KindOpenAPI = "openapi"

// MaxSpec bounds an OpenAPI document.
const MaxSpec = 5 << 20

// maxOperations bounds the tools one document yields.
const maxOperations = 500

// maxSchema bounds one tool's input schema, after $refs are resolved.
const maxSchema = 100 << 10

// Operation is how the hub calls an OpenAPI tool: the method, the path
// template and where each argument goes.
type Operation struct {
	Method string  `json:"method"`
	Path   string  `json:"path"`
	Params []Param `json:"params,omitempty"`
	// Body is the argument that holds the JSON request body.
	Body string `json:"body,omitempty"`
}

// Param maps an argument to a path, query or header parameter.
type Param struct {
	Arg  string `json:"arg"`
	Name string `json:"name"`
	In   string `json:"in"`
}

// toolDef is a tool as a source describes it, before it is stored.
type toolDef struct {
	Name, Title, Description string
	Schema                   []byte
	Annotations              string
	Op                       string // the Operation, as JSON; empty for MCP tools
}

// apiDoc is a parsed OpenAPI document.
type apiDoc struct {
	root map[string]any
}

// parseSpec reads an OpenAPI 3 document, in JSON or YAML.
func parseSpec(raw []byte) (*apiDoc, error) {
	if len(raw) == 0 {
		return nil, errors.New("the document is empty")
	}
	if len(raw) > MaxSpec {
		return nil, fmt.Errorf("the document has more than %d MB", MaxSpec>>20)
	}
	var v any
	if t := bytes.TrimSpace(raw); len(t) > 0 && t[0] == '{' {
		if err := json.Unmarshal(t, &v); err != nil {
			return nil, fmt.Errorf("not valid JSON: %w", err)
		}
	} else if err := yaml.Unmarshal(raw, &v); err != nil {
		return nil, fmt.Errorf("not valid YAML or JSON: %w", err)
	}
	root, ok := normalize(v).(map[string]any)
	if !ok {
		return nil, errors.New("not an OpenAPI document")
	}
	if _, ok := root["swagger"]; ok {
		return nil, errors.New("this is Swagger 2.0; convert it to OpenAPI 3 (for example with swagger2openapi)")
	}
	if ver, _ := root["openapi"].(string); !strings.HasPrefix(ver, "3.") {
		return nil, errors.New("not an OpenAPI 3 document: it has no openapi: 3.x field")
	}
	if _, ok := root["paths"].(map[string]any); !ok {
		return nil, errors.New("the document has no paths")
	}
	return &apiDoc{root: root}, nil
}

// normalize turns YAML maps with non-string keys (like response codes)
// into map[string]any.
func normalize(v any) any {
	switch x := v.(type) {
	case map[string]any:
		for k, e := range x {
			x[k] = normalize(e)
		}
		return x
	case map[any]any:
		m := make(map[string]any, len(x))
		for k, e := range x {
			m[fmt.Sprint(k)] = normalize(e)
		}
		return m
	case []any:
		for i, e := range x {
			x[i] = normalize(e)
		}
		return x
	}
	return v
}

var serverVarRE = regexp.MustCompile(`\{([^{}]+)\}`)

// server returns the document's first server address, its variables
// replaced by their defaults and resolved against where the document came
// from.
func (d *apiDoc) server(specURL string) string {
	list, _ := d.root["servers"].([]any)
	if len(list) == 0 {
		return ""
	}
	s, _ := list[0].(map[string]any)
	raw, _ := s["url"].(string)
	vars, _ := s["variables"].(map[string]any)
	raw = serverVarRE.ReplaceAllStringFunc(raw, func(m string) string {
		v, _ := vars[m[1:len(m)-1]].(map[string]any)
		d, _ := v["default"].(string)
		return d
	})
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	if !u.IsAbs() {
		base, err := url.Parse(specURL)
		if err != nil || !base.IsAbs() {
			return ""
		}
		u = base.ResolveReference(u)
	}
	return strings.TrimRight(u.String(), "/")
}

// resolver inlines local $refs, with a budget so a document full of shared
// schemas cannot grow without bound, and cuts cycles.
type resolver struct {
	root   map[string]any
	budget int
}

func (r *resolver) pointer(ref string) (any, bool) {
	if !strings.HasPrefix(ref, "#/") {
		return nil, false
	}
	var cur any = r.root
	for _, part := range strings.Split(ref[2:], "/") {
		part = strings.ReplaceAll(strings.ReplaceAll(part, "~1", "/"), "~0", "~")
		if p, err := url.PathUnescape(part); err == nil {
			part = p
		}
		m, ok := cur.(map[string]any)
		if !ok {
			return nil, false
		}
		if cur, ok = m[part]; !ok {
			return nil, false
		}
	}
	return cur, true
}

// dropped are OpenAPI keys an agent does not need to call the API.
var dropped = map[string]bool{"example": true, "examples": true, "xml": true, "externalDocs": true, "discriminator": true}

func (r *resolver) resolve(v any, chain []string) any {
	r.budget--
	if r.budget < 0 {
		return map[string]any{}
	}
	switch x := v.(type) {
	case map[string]any:
		if ref, ok := x["$ref"].(string); ok {
			if slices.Contains(chain, ref) || len(chain) > 32 {
				return map[string]any{"type": "object"} // a cycle: stop here
			}
			target, ok := r.pointer(ref)
			if !ok {
				return map[string]any{}
			}
			return r.resolve(target, append(chain, ref))
		}
		m := make(map[string]any, len(x))
		for k, e := range x {
			if dropped[k] {
				continue
			}
			m[k] = r.resolve(e, chain)
		}
		return m
	case []any:
		out := make([]any, len(x))
		for i, e := range x {
			out[i] = r.resolve(e, chain)
		}
		return out
	}
	return v
}

var methods = []string{"get", "put", "post", "delete", "patch", "head", "options"}

var nameRE = regexp.MustCompile(`[^A-Za-z0-9_.-]+`)

var underscoresRE = regexp.MustCompile(`__+`)

// tools turns the document's operations into tools. skipHeader says which
// header parameters the hub sets itself (the credential); skipped lists
// operations it cannot call.
func (d *apiDoc) tools(slug string, skipHeader func(string) bool) (defs []toolDef, skipped []string) {
	paths := d.root["paths"].(map[string]any)
	keys := make([]string, 0, len(paths))
	for k := range paths {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	used := map[string]bool{}
	maxName := 128 - len(slug) - len(Separator)
	for _, path := range keys {
		r := &resolver{root: d.root, budget: 200_000}
		item, _ := r.resolve(paths[path], nil).(map[string]any)
		if item == nil || !strings.HasPrefix(path, "/") {
			continue
		}
		for _, method := range methods {
			op, ok := item[method].(map[string]any)
			if !ok {
				continue
			}
			if len(defs) >= maxOperations {
				skipped = append(skipped, strings.ToUpper(method)+" "+path)
				continue
			}
			name, _ := op["operationId"].(string)
			if name == "" {
				name = method + "_" + path
			}
			name = strings.Trim(underscoresRE.ReplaceAllString(nameRE.ReplaceAllString(name, "_"), "_"), "_")
			if len(name) > maxName {
				name = name[:maxName]
			}
			for base, n := name, 2; used[name] || name == ""; n++ {
				suffix := fmt.Sprintf("_%d", n)
				name = base
				if len(name)+len(suffix) > maxName {
					name = name[:maxName-len(suffix)]
				}
				name += suffix
			}
			def, ok := d.operation(method, path, item, op, skipHeader)
			if !ok {
				skipped = append(skipped, name)
				continue
			}
			used[name] = true
			def.Name = name
			defs = append(defs, def)
		}
	}
	return defs, skipped
}

func (d *apiDoc) operation(method, path string, item, op map[string]any, skipHeader func(string) bool) (toolDef, bool) {
	type param struct {
		name, in, desc string
		required       bool
		schema         any
	}
	var params []param
	seen := map[string]int{}
	for _, list := range []any{item["parameters"], op["parameters"]} { // the operation's override the path's
		ps, _ := list.([]any)
		for _, p := range ps {
			m, _ := p.(map[string]any)
			name, _ := m["name"].(string)
			in, _ := m["in"].(string)
			if name == "" {
				continue
			}
			pr := param{name: name, in: in}
			pr.desc, _ = m["description"].(string)
			pr.required, _ = m["required"].(bool)
			pr.schema = m["schema"]
			if pr.schema == nil {
				if content, ok := m["content"].(map[string]any); ok {
					for _, mt := range content {
						if mm, ok := mt.(map[string]any); ok {
							pr.schema = mm["schema"]
							break
						}
					}
				}
			}
			k := in + "\x00" + name
			if i, ok := seen[k]; ok {
				params[i] = pr
			} else {
				seen[k] = len(params)
				params = append(params, pr)
			}
		}
	}
	props := map[string]any{}
	var required []string
	o := Operation{Method: strings.ToUpper(method), Path: path}
	taken := map[string]bool{}
	for _, p := range params {
		switch p.in {
		case "path", "query":
		case "header":
			if skipHeader(p.name) {
				continue
			}
		default: // cookie
			if p.required {
				return toolDef{}, false
			}
			continue
		}
		if p.in == "path" {
			p.required = true
		}
		arg := p.name
		if taken[arg] || arg == "body" {
			arg = p.in + "_" + p.name
		}
		taken[arg] = true
		schema, _ := p.schema.(map[string]any)
		prop := map[string]any{}
		for k, v := range schema {
			prop[k] = v
		}
		if len(prop) == 0 {
			prop["type"] = "string"
		}
		if p.desc != "" {
			prop["description"] = p.desc
		}
		props[arg] = prop
		if p.required {
			required = append(required, arg)
		}
		o.Params = append(o.Params, Param{Arg: arg, Name: p.name, In: p.in})
	}
	if rb, ok := op["requestBody"].(map[string]any); ok {
		req, _ := rb["required"].(bool)
		content, _ := rb["content"].(map[string]any)
		var schema any
		found := false
		for _, ct := range sortedKeys(content) {
			if mt, _, _ := mime.ParseMediaType(ct); mt == "application/json" || strings.HasSuffix(mt, "+json") {
				m, _ := content[ct].(map[string]any)
				schema, found = m["schema"], true
				break
			}
		}
		switch {
		case found:
			arg := "body"
			if taken[arg] {
				arg = "request_body"
			}
			prop, _ := schema.(map[string]any)
			if prop == nil {
				prop = map[string]any{}
			}
			if desc, _ := rb["description"].(string); desc != "" {
				prop = cloneWith(prop, "description", desc)
			}
			props[arg] = prop
			if req {
				required = append(required, arg)
			}
			o.Body = arg
		case req:
			return toolDef{}, false // only forms or files: not callable as JSON
		}
	}
	in := map[string]any{"type": "object", "properties": props}
	if len(required) > 0 {
		in["required"] = required
	}
	schema, err := json.Marshal(in)
	if err != nil {
		return toolDef{}, false
	}
	if len(schema) > maxSchema {
		// Too large to send to an agent: keep the parameters, describe the body loosely.
		if o.Body != "" {
			props[o.Body] = map[string]any{"type": "object", "description": "The JSON request body. Its schema is too large to show; see the API's documentation."}
		}
		if schema, err = json.Marshal(in); err != nil || len(schema) > maxSchema {
			return toolDef{}, false
		}
	}
	summary, _ := op["summary"].(string)
	desc, _ := op["description"].(string)
	text := summary
	if desc != "" && desc != summary {
		if text != "" {
			text += "\n\n"
		}
		text += desc
	}
	if text != "" {
		text += "\n\n"
	}
	text += o.Method + " " + o.Path
	ann := map[string]bool{}
	switch o.Method {
	case "GET", "HEAD", "OPTIONS":
		ann["readOnlyHint"] = true
	case "DELETE":
		ann["destructiveHint"] = true
		ann["idempotentHint"] = true
	case "PUT":
		ann["idempotentHint"] = true
	}
	annJSON := ""
	if len(ann) > 0 {
		b, _ := json.Marshal(ann)
		annJSON = string(b)
	}
	opJSON, _ := json.Marshal(o)
	return toolDef{Title: truncate(summary, 200), Description: text, Schema: schema, Annotations: annJSON, Op: string(opJSON)}, true
}

func sortedKeys(m map[string]any) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func cloneWith(m map[string]any, k string, v any) map[string]any {
	out := make(map[string]any, len(m)+1)
	for a, b := range m {
		out[a] = b
	}
	out[k] = v
	return out
}

// specBytes returns a connector's OpenAPI document: the one uploaded, or
// the one at its address.
func (s *Service) specBytes(ctx context.Context, org, slug, specURL string) ([]byte, error) {
	ctx = tenant.Org(ctx, org)
	var stored string
	if slug != "" {
		if err := s.db.QueryRowContext(ctx, `SELECT spec FROM connectors WHERE org = $1 AND slug = $2`, org, slug).Scan(&stored); err != nil {
			return nil, err
		}
	}
	if stored != "" {
		return []byte(stored), nil
	}
	return s.fetchSpec(ctx, specURL)
}

// fetchSpec downloads an OpenAPI document. It carries no credential.
func (s *Service) fetchSpec(ctx context.Context, raw string) ([]byte, error) {
	if raw == "" {
		return nil, errors.New("there is no OpenAPI document: give its address or upload it")
	}
	ctx, cancel := context.WithTimeout(ctx, s.timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, raw, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json, application/yaml, text/yaml, */*")
	req.Header.Set("User-Agent", "fireguild/"+Version)
	resp, err := s.hc.Do(req)
	if err != nil {
		return nil, fmt.Errorf("cannot fetch the OpenAPI document: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("the OpenAPI document at %s answered %s", raw, resp.Status)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, MaxSpec+1))
	if err != nil {
		return nil, err
	}
	if len(b) > MaxSpec {
		return nil, fmt.Errorf("the OpenAPI document has more than %d MB", MaxSpec>>20)
	}
	return b, nil
}

// openAPITools reads a connector's operations.
func (s *Service) openAPITools(ctx context.Context, c Connector) ([]toolDef, []string, error) {
	ctx = tenant.Org(ctx, c.Org)
	raw, err := s.specBytes(ctx, c.Org, c.Slug, c.URL)
	if err != nil {
		return nil, nil, err
	}
	doc, err := parseSpec(raw)
	if err != nil {
		return nil, nil, fmt.Errorf("the OpenAPI document: %w", err)
	}
	defs, skipped := doc.tools(c.Slug, func(h string) bool { return reservedHeader(h) || isAuthHeader(h) || strings.EqualFold(h, c.Header) })
	return defs, skipped, nil
}

func isAuthHeader(h string) bool {
	return strings.EqualFold(h, "Authorization") || strings.EqualFold(h, "Proxy-Authorization") || strings.EqualFold(h, "User-Agent")
}

// apiError is a call the agent got wrong: it goes back as a tool error.
type apiError string

func (e apiError) Error() string { return string(e) }

// request builds the HTTP request of an operation from the agent's
// arguments. It never leaves the connector's base address.
func (o Operation) request(ctx context.Context, base string, args json.RawMessage) (*http.Request, error) {
	in := map[string]any{}
	if len(args) > 0 && string(args) != "null" {
		dec := json.NewDecoder(bytes.NewReader(args))
		dec.UseNumber()
		if err := dec.Decode(&in); err != nil {
			return nil, apiError("the arguments must be a JSON object")
		}
	}
	known := map[string]bool{o.Body: o.Body != ""}
	for _, p := range o.Params {
		known[p.Arg] = true
	}
	for k := range in {
		if !known[k] {
			return nil, apiError(fmt.Sprintf("unknown argument %q", k))
		}
	}
	path := o.Path
	q := url.Values{}
	header := http.Header{}
	for _, p := range o.Params {
		v, ok := in[p.Arg]
		if !ok || v == nil {
			if p.In == "path" {
				return nil, apiError(fmt.Sprintf("the argument %q is required", p.Arg))
			}
			continue
		}
		switch p.In {
		case "path":
			s := scalar(v)
			if s == "" || s == "." || s == ".." {
				return nil, apiError(fmt.Sprintf("the argument %q cannot be %q", p.Arg, s))
			}
			path = strings.ReplaceAll(path, "{"+p.Name+"}", url.PathEscape(s))
		case "query":
			if list, ok := v.([]any); ok {
				for _, e := range list {
					q.Add(p.Name, scalar(e))
				}
			} else {
				q.Set(p.Name, scalar(v))
			}
		case "header":
			s := scalar(v)
			if strings.ContainsAny(s, "\r\n") {
				return nil, apiError(fmt.Sprintf("the argument %q cannot hold a line break", p.Arg))
			}
			header.Set(p.Name, s)
		}
	}
	if strings.ContainsAny(path, "{}") {
		return nil, apiError("the path has parameters the operation does not describe: " + path)
	}
	target := strings.TrimRight(base, "/") + path
	if enc := q.Encode(); enc != "" {
		target += "?" + enc
	}
	u, err := url.Parse(target)
	b, berr := url.Parse(base)
	if err != nil || berr != nil || u.Scheme != b.Scheme || u.Host != b.Host {
		return nil, fmt.Errorf("the operation %s %s leaves the connector's address", o.Method, o.Path)
	}
	var body io.Reader
	if v, ok := in[o.Body]; ok && o.Body != "" {
		raw, err := json.Marshal(v)
		if err != nil {
			return nil, apiError("the body is not valid JSON")
		}
		body = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, o.Method, u.String(), body)
	if err != nil {
		return nil, err
	}
	for k, v := range header {
		req.Header[k] = v
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("Accept", "application/json, */*;q=0.5")
	req.Header.Set("User-Agent", "fireguild/"+Version)
	return req, nil
}

// scalar writes an argument as it goes in a path, query or header.
func scalar(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case json.Number:
		return x.String()
	case bool:
		if x {
			return "true"
		}
		return "false"
	}
	b, _ := json.Marshal(v)
	return string(b)
}

// apiClient calls the API: redirects stay on the base address's origin, so
// the credential never follows one elsewhere.
func (s *Service) apiClient() *http.Client {
	base := s.hc.Transport
	if base == nil {
		base = http.DefaultTransport
	}
	return &http.Client{Transport: base, Timeout: s.timeout, CheckRedirect: func(r *http.Request, via []*http.Request) error {
		if len(via) >= 5 {
			return errors.New("too many redirects")
		}
		if r.URL.Scheme != via[0].URL.Scheme || r.URL.Host != via[0].URL.Host {
			return fmt.Errorf("the API redirected to another address (%s); the hub does not follow it", r.URL.Host)
		}
		return nil
	}}
}

// callOperation calls an OpenAPI tool as user.
func (s *Service) callOperation(ctx context.Context, c Connector, t Tool, user string, args json.RawMessage) (*mcp.CallToolResult, error) {
	ctx = tenant.Org(ctx, c.Org)
	if t.Op == nil {
		return nil, fmt.Errorf("%s has no operation: sync the connector again", t.FullName())
	}
	req, err := t.Op.request(ctx, c.BaseURL, args)
	var bad apiError
	if errors.As(err, &bad) {
		return errorText(string(bad)), nil
	}
	if err != nil {
		return nil, err
	}
	name, value, err := s.credential(ctx, c, sessionUser(c, user))
	if err != nil {
		return nil, err
	}
	if name != "" {
		req.Header.Set(name, value)
	}
	resp, err := s.apiClient().Do(req)
	if err != nil {
		return nil, fmt.Errorf("cannot reach %s: %w", c.BaseURL, err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, MaxResult+1))
	if err != nil {
		return nil, err
	}
	if len(body) > MaxResult {
		return nil, fmt.Errorf("%s answered with more than the %d KB the hub passes on", t.FullName(), MaxResult/1024)
	}
	if resp.StatusCode == http.StatusUnauthorized && PerPerson(c.Auth) {
		reason := "the server no longer accepts your credential"
		s.db.ExecContext(context.WithoutCancel(ctx), `UPDATE connector_accounts SET error = $1 WHERE org = $2 AND connector = $3 AND user_id = $4`,
			reason, c.Org, c.Slug, user)
		return nil, s.needAccount(c, reason)
	}
	text := string(body)
	ct, _, _ := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	textual := ct == "" || strings.HasPrefix(ct, "text/") || strings.Contains(ct, "json") || strings.Contains(ct, "xml")
	if !textual {
		text = fmt.Sprintf("(%d bytes of %s)", len(body), ct)
	}
	if resp.StatusCode >= 400 {
		return errorText(fmt.Sprintf("HTTP %s: %s", resp.Status, text)), nil
	}
	if text == "" {
		text = "HTTP " + resp.Status
	}
	res := &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: text}}}
	if t := bytes.TrimSpace(body); textual && len(t) > 0 && t[0] == '{' && json.Valid(t) {
		res.StructuredContent = json.RawMessage(t)
	}
	return res, nil
}

func errorText(msg string) *mcp.CallToolResult {
	return &mcp.CallToolResult{IsError: true, Content: []mcp.Content{&mcp.TextContent{Text: msg}}}
}
