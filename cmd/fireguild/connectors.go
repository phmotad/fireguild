package main

import (
	"context"
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/phmotad/fireguild/internal/connect"
)

// Connectors of the gateway (docs/spec/04, 11). The CLI runs on the server
// as its operator, so it may set an organization credential.
func init() {
	commands["connectors list"] = func(e *env) error {
		if err := e.need("org"); err != nil {
			return err
		}
		list, err := e.hub.Connect.List(context.Background(), e.s("org"))
		if err != nil {
			return err
		}
		return e.print(list)
	}
	commands["connectors add"] = func(e *env) error {
		if err := e.need("org", "name"); err != nil {
			return err
		}
		in := connect.Input{Slug: e.s("name"), Title: e.s("title"), Kind: e.s("kind"), URL: e.s("url"), BaseURL: e.s("base-url"),
			Auth: e.s("auth"), Header: e.s("header"), ClientID: e.s("client-id")}
		if f := e.s("spec"); f != "" {
			b, err := os.ReadFile(f)
			if err != nil {
				return err
			}
			in.Spec, in.Kind = string(b), connect.KindOpenAPI
		}
		if in.Kind == "" {
			if c, err := e.hub.Connect.Get(context.Background(), e.s("org"), in.Slug); err == nil {
				in.Kind = c.Kind
			}
		}
		if in.URL == "" && in.Kind != connect.KindOpenAPI {
			return fmt.Errorf("-url is required")
		}
		if v := e.s("key-env"); v != "" {
			if in.Secret = strings.TrimSpace(os.Getenv(v)); in.Secret == "" {
				return fmt.Errorf("$%s is empty", v)
			}
			if in.Auth == "" {
				in.Auth = connect.AuthOrg
			}
		}
		if v := e.s("client-secret-env"); v != "" {
			if in.ClientSecret = strings.TrimSpace(os.Getenv(v)); in.ClientSecret == "" {
				return fmt.Errorf("$%s is empty", v)
			}
		}
		if in.Auth == "" {
			in.Auth = connect.AuthNone
			if c, err := e.hub.Connect.Get(context.Background(), e.s("org"), in.Slug); err == nil {
				in.Auth = c.Auth // keep the kind of credential, and the stored one
			}
		}
		c, err := e.hub.Connect.Save(context.Background(), e.s("org"), in, e.actor, true)
		if err != nil {
			return err
		}
		e.record(e.s("org"), "connector.save", c.Slug, map[string]any{"kind": c.Kind, "url": c.URL, "base_url": c.BaseURL, "spec_uploaded": in.Spec != "",
			"auth": c.Auth, "header": c.Header, "secret_changed": in.Secret != "", "client_id": c.ClientID})
		if c.SyncNeedsAccount() {
			fmt.Fprintln(e.out, "Saved. Each person connects their own account in the panel (Connectors); then read the tools with connectors sync -user <someone who connected>.")
			return e.print(c)
		}
		res, err := e.hub.Connect.Sync(context.Background(), e.s("org"), c.Slug, "")
		if err != nil {
			fmt.Fprintf(e.out, "Saved, but the tools could not be read: %v\n", err)
			return e.print(c)
		}
		e.record(e.s("org"), "connector.sync", c.Slug, map[string]any{"tools": res.Tools, "added": res.Added, "changed": res.Changed, "gone": res.Gone})
		fmt.Fprintf(e.out, "Saved; %d tools found, all disabled until you enable them (connectors enable).\n", res.Tools)
		if len(res.Skipped) > 0 {
			fmt.Fprintf(e.out, "Skipped (not callable as JSON, or names agents cannot use): %s\n", strings.Join(res.Skipped, ", "))
		}
		return e.print(c)
	}
	commands["connectors sync"] = func(e *env) error {
		if err := e.need("org", "name"); err != nil {
			return err
		}
		res, err := e.hub.Connect.Sync(context.Background(), e.s("org"), e.s("name"), e.s("user"))
		if err != nil {
			return err
		}
		e.record(e.s("org"), "connector.sync", e.s("name"), map[string]any{"tools": res.Tools, "added": res.Added, "changed": res.Changed, "gone": res.Gone})
		return e.print(res)
	}
	commands["connectors tools"] = func(e *env) error {
		if err := e.need("org", "name"); err != nil {
			return err
		}
		tools, err := e.hub.Connect.Tools(context.Background(), e.s("org"), e.s("name"))
		if err != nil {
			return err
		}
		for _, t := range tools {
			state := "off"
			switch {
			case t.Gone:
				state = "gone"
			case t.Changed:
				state = "changed: enable it again to approve"
			case t.Enabled:
				state = "on"
			}
			fmt.Fprintf(e.out, "%-40s %-8s %s\n", t.FullName(), state, oneLine(t.Description, 80))
		}
		return nil
	}
	commands["connectors enable"] = func(e *env) error {
		if err := e.need("org", "name", "tools"); err != nil {
			return err
		}
		all := e.s("tools") == "all"
		var names []string
		if !all && e.s("tools") != "none" {
			names = strings.Split(e.s("tools"), ",")
		}
		missing, err := e.hub.Connect.SetTools(context.Background(), e.s("org"), e.s("name"), names, all)
		if err != nil {
			return err
		}
		e.record(e.s("org"), "connector.tools", e.s("name"), map[string]any{"enabled": e.s("tools")})
		if len(missing) > 0 {
			return fmt.Errorf("enabled the others; not found: %s", strings.Join(missing, ", "))
		}
		return nil
	}
	commands["connectors policy"] = func(e *env) error {
		if err := e.need("org", "name", "tools", "policy"); err != nil {
			return err
		}
		policies := map[string]string{}
		for _, n := range connect.SplitList(e.s("tools")) {
			policies[n] = e.s("policy")
		}
		missing, err := e.hub.Connect.SetPolicies(context.Background(), e.s("org"), e.s("name"), policies)
		if err != nil {
			return err
		}
		e.record(e.s("org"), "connector.tools", e.s("name"), map[string]any{"policies": policies})
		if len(missing) > 0 {
			return fmt.Errorf("set the others; not found: %s", strings.Join(missing, ", "))
		}
		return nil
	}
	commands["connectors profiles"] = func(e *env) error {
		if err := e.need("org"); err != nil {
			return err
		}
		list, err := e.hub.Connect.Profiles(context.Background(), e.s("org"))
		if err != nil {
			return err
		}
		return e.print(list)
	}
	commands["connectors profile"] = func(e *env) error {
		if err := e.need("org", "profile"); err != nil {
			return err
		}
		if e.s("tools") == "none" {
			if err := e.hub.Connect.RemoveProfile(context.Background(), e.s("org"), e.s("profile")); err != nil {
				return err
			}
			e.record(e.s("org"), "connector.profile.remove", e.s("profile"), nil)
			return nil
		}
		pr, err := e.hub.Connect.SaveProfile(context.Background(), e.s("org"), e.s("profile"), connect.SplitList(e.s("tools")), e.actor)
		if err != nil {
			return err
		}
		e.record(e.s("org"), "connector.profile", pr.Name, map[string]any{"tools": pr.Tools})
		return e.print(pr)
	}
	commands["connectors grant"] = func(e *env) error {
		if err := e.need("org", "name", "subject"); err != nil {
			return err
		}
		kind, subject, err := connect.ParseGrant(e.s("subject"))
		if err != nil {
			return err
		}
		if err := e.hub.Connect.Grant(context.Background(), e.s("org"), e.s("name"), kind, subject, e.actor); err != nil {
			return err
		}
		e.record(e.s("org"), "connector.grant", e.s("name"), map[string]any{"kind": kind, "subject": subject})
		return nil
	}
	commands["connectors revoke"] = func(e *env) error {
		if err := e.need("org", "name", "subject"); err != nil {
			return err
		}
		kind, subject, err := connect.ParseGrant(e.s("subject"))
		if err != nil {
			return err
		}
		if err := e.hub.Connect.Revoke(context.Background(), e.s("org"), e.s("name"), kind, subject); err != nil {
			return err
		}
		e.record(e.s("org"), "connector.revoke", e.s("name"), map[string]any{"kind": kind, "subject": subject})
		return nil
	}
	commands["connectors grants"] = func(e *env) error {
		if err := e.need("org", "name"); err != nil {
			return err
		}
		g, err := e.hub.Connect.Grants(context.Background(), e.s("org"), e.s("name"))
		if err != nil {
			return err
		}
		return e.print(g)
	}
	for _, c := range []struct {
		name string
		off  bool
	}{{"off", true}, {"on", false}} {
		commands["connectors "+c.name] = func(e *env) error {
			if err := e.need("org", "name"); err != nil {
				return err
			}
			if err := e.hub.Connect.SetDisabled(context.Background(), e.s("org"), e.s("name"), c.off, e.actor); err != nil {
				return err
			}
			e.record(e.s("org"), "connector."+c.name, e.s("name"), nil)
			return nil
		}
	}
	commands["connectors accounts"] = func(e *env) error {
		if err := e.need("org", "name"); err != nil {
			return err
		}
		list, err := e.hub.Connect.Accounts(context.Background(), e.s("org"), e.s("name"))
		if err != nil {
			return err
		}
		return e.print(list)
	}
	commands["connectors remove"] = func(e *env) error {
		if err := e.need("org", "name"); err != nil {
			return err
		}
		if err := e.hub.Connect.Remove(context.Background(), e.s("org"), e.s("name")); err != nil {
			return err
		}
		e.record(e.s("org"), "connector.remove", e.s("name"), nil)
		return nil
	}
	commands["connectors calls"] = func(e *env) error {
		if err := e.need("org"); err != nil {
			return err
		}
		limit := 50
		if v := e.s("limit"); v != "" {
			n, err := strconv.Atoi(v)
			if err != nil {
				return fmt.Errorf("-limit is a number")
			}
			limit = n
		}
		calls, err := e.hub.Connect.Calls(context.Background(), e.s("org"), e.s("name"), limit)
		if err != nil {
			return err
		}
		return e.print(calls)
	}
}

func oneLine(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	if len([]rune(s)) > n {
		return string([]rune(s)[:n-1]) + "…"
	}
	return s
}
