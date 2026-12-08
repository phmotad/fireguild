package config

import (
	"flag"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/phmotad/fireguild/internal/contract"
)

var update = flag.Bool("update", false, "rewrite the frozen contracts in testdata")

// keys lists the YAML keys of t, each with its kind: a.b for a field of a
// field, a.* for a map's entries, a[] for a list's items.
func keys(prefix string, t reflect.Type, out map[string]string) {
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	if t == reflect.TypeOf(time.Duration(0)) {
		out[prefix] = "duration"
		return
	}
	switch t.Kind() {
	case reflect.Struct:
		for i := 0; i < t.NumField(); i++ {
			f := t.Field(i)
			if !f.IsExported() {
				continue
			}
			tag, opts, _ := strings.Cut(f.Tag.Get("yaml"), ",")
			if tag == "-" {
				continue
			}
			if strings.Contains(opts, "inline") {
				keys(prefix, f.Type, out)
				continue
			}
			if tag == "" {
				tag = strings.ToLower(f.Name)
			}
			name := tag
			if prefix != "" {
				name = prefix + "." + tag
			}
			keys(name, f.Type, out)
		}
		if prefix != "" {
			if _, ok := out[prefix]; !ok {
				out[prefix] = "object"
			}
		}
	case reflect.Map:
		out[prefix] = "map"
		keys(prefix+".*", t.Elem(), out)
	case reflect.Slice, reflect.Array:
		out[prefix] = "list"
		keys(prefix+"[]", t.Elem(), out)
	default:
		out[prefix] = t.Kind().String()
	}
}

// The configuration file's keys are API: a 1.x hub reads a 1.0 file.
func TestContractConfig(t *testing.T) {
	now := map[string]string{}
	keys("", reflect.TypeOf(Config{}), now)
	contract.Frozen(t, *update, "config.json", now, func(prev map[string]string) []string {
		var out []string
		for k, kind := range prev {
			switch cur, ok := now[k]; {
			case !ok:
				out = append(out, "key "+k+" was removed")
			case cur != kind:
				out = append(out, "key "+k+" changed from "+kind+" to "+cur)
			}
		}
		sort.Strings(out)
		return out
	})
}

// The FIREGUILD_* environment variables are API too. They are read all
// over the code, so the test looks for them in it.
func TestContractEnv(t *testing.T) {
	re := regexp.MustCompile(`FIREGUILD_[A-Z_]+`)
	seen := map[string]bool{}
	root := filepath.Join("..", "..")
	err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && (d.Name() == ".git" || d.Name() == "testdata" || d.Name() == "node_modules") {
			return filepath.SkipDir
		}
		if d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		for _, v := range re.FindAllString(string(b), -1) {
			if !strings.HasPrefix(v, "FIREGUILD_TEST_") {
				seen[v] = true
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	var now []string
	for v := range seen {
		now = append(now, v)
	}
	sort.Strings(now)
	contract.Frozen(t, *update, "env.json", now, contract.Removed("environment variable", now))
}
