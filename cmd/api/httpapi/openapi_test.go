package httpapi

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
)

// parsedOpenAPI is read once: env.do asks for it at every request.
var parsedOpenAPI = sync.OnceValues(func() (d map[string]any, err error) {
	err = json.Unmarshal(openAPIDoc, &d)
	return d, err
})

func openAPIMap(t *testing.T) map[string]any {
	t.Helper()
	d, err := parsedOpenAPI()
	if err != nil {
		t.Fatal(err)
	}
	return d
}

// Every route is described with its method, and nothing else is.
func TestOpenAPIDescribesEveryRoute(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	re := regexp.MustCompile(`sv\.route\("([A-Z]+)", "([^"]+)"`)
	var code, doc []string
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		src, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range re.FindAllStringSubmatch(string(src), -1) {
			code = append(code, m[1]+" "+m[2])
		}
	}
	for path, ops := range openAPIMap(t)["paths"].(map[string]any) {
		for method := range ops.(map[string]any) {
			doc = append(doc, strings.ToUpper(method)+" "+path)
		}
	}
	slices.Sort(code)
	slices.Sort(doc)
	if len(code) < 12 || !slices.Equal(code, doc) {
		t.Fatalf("routes in the code:\n%s\nin openapi.json:\n%s", strings.Join(code, "\n"), strings.Join(doc, "\n"))
	}
}

func resolveRef(t *testing.T, d map[string]any, ref string) map[string]any {
	t.Helper()
	var cur any = d
	for _, k := range strings.Split(strings.TrimPrefix(ref, "#/"), "/") {
		m, ok := cur.(map[string]any)
		if !ok || m[k] == nil {
			t.Fatalf("openapi.json: %s leads nowhere", ref)
		}
		cur = m[k]
	}
	return cur.(map[string]any)
}

func TestOpenAPIReferencesResolve(t *testing.T) {
	d := openAPIMap(t)
	var walk func(any)
	walk = func(v any) {
		switch x := v.(type) {
		case map[string]any:
			if ref, ok := x["$ref"].(string); ok {
				resolveRef(t, d, ref)
			}
			for _, y := range x {
				walk(y)
			}
		case []any:
			for _, y := range x {
				walk(y)
			}
		}
	}
	walk(d)
}

// mismatch compares a reply with its schema: types, patterns, constants, and
// the exact set of fields. It knows the keywords openapi.json uses.
func mismatch(t *testing.T, d, schema map[string]any, v any, at string) string {
	if ref, ok := schema["$ref"].(string); ok {
		return mismatch(t, d, resolveRef(t, d, ref), v, at)
	}
	if alts, ok := schema["anyOf"].([]any); ok {
		first := ""
		for _, s := range alts {
			m := mismatch(t, d, s.(map[string]any), v, at)
			if m == "" {
				return ""
			}
			if first == "" {
				first = m
			}
		}
		return first
	}
	if c, ok := schema["const"]; ok && c != v {
		return fmt.Sprintf("%s: %v, want %v", at, v, c)
	}
	if e, ok := schema["enum"].([]any); ok && !slices.Contains(e, v) {
		return fmt.Sprintf("%s: %v is not in the enum", at, v)
	}
	switch schema["type"] {
	case "object":
		o, ok := v.(map[string]any)
		if !ok {
			return at + ": not an object"
		}
		props := schema["properties"].(map[string]any)
		for _, k := range schema["required"].([]any) {
			if _, ok := o[k.(string)]; !ok {
				return fmt.Sprintf("%s: no field %q", at, k)
			}
		}
		for k, x := range o {
			p, ok := props[k].(map[string]any)
			if !ok {
				return fmt.Sprintf("%s: field %q is not described", at, k)
			}
			if m := mismatch(t, d, p, x, at+"."+k); m != "" {
				return m
			}
		}
	case "array":
		l, ok := v.([]any)
		if !ok {
			return at + ": not a list"
		}
		for i, x := range l {
			if m := mismatch(t, d, schema["items"].(map[string]any), x, fmt.Sprintf("%s[%d]", at, i)); m != "" {
				return m
			}
		}
	case "string":
		s, ok := v.(string)
		if !ok {
			return at + ": not a string"
		}
		if p, ok := schema["pattern"].(string); ok && !regexp.MustCompile(p).MatchString(s) {
			return fmt.Sprintf("%s: %q does not match %s", at, s, p)
		}
	case "integer":
		if f, ok := v.(float64); !ok || f != float64(int64(f)) {
			return at + ": not a whole number"
		}
	case "boolean":
		if _, ok := v.(bool); !ok {
			return at + ": not a boolean"
		}
	default:
		return fmt.Sprintf("%s: the test does not know type %v", at, schema["type"])
	}
	return ""
}

// describedPath is the path of openapi.json a request falls under, or "".
func describedPath(d map[string]any, method, url string) string {
	path, _, _ := strings.Cut(url, "?")
	found := ""
	for p, ops := range d["paths"].(map[string]any) {
		if ops.(map[string]any)[strings.ToLower(method)] == nil {
			continue
		}
		re := regexp.MustCompile(`\\\{[^}]*\\\}`).ReplaceAllString(regexp.QuoteMeta(p), `[^/]+`)
		if p == path {
			return p
		}
		if regexp.MustCompile("^" + re + "$").MatchString(path) {
			found = p
		}
	}
	return found
}

// checkDescribed holds a reply against openapi.json. env.do calls it, so every
// reply of this package's tests is checked, failures included.
func checkDescribed(t *testing.T, r reply, method, url string) {
	t.Helper()
	d := openAPIMap(t)
	path := describedPath(d, method, url)
	if path == "" || r.Code == http.StatusMethodNotAllowed || r.Code == http.StatusNoContent {
		return
	}
	op := d["paths"].(map[string]any)[path].(map[string]any)[strings.ToLower(method)].(map[string]any)
	resp, ok := op["responses"].(map[string]any)[fmt.Sprint(r.Code)].(map[string]any)
	if !ok {
		t.Fatalf("openapi.json: %s %s does not describe status %d: %s", method, path, r.Code, r.Raw)
	}
	if ref, ok := resp["$ref"].(string); ok {
		resp = resolveRef(t, d, ref)
	}
	schema := resp["content"].(map[string]any)["application/json"].(map[string]any)["schema"].(map[string]any)
	if m := mismatch(t, d, schema, r.Body, "reply"); m != "" {
		t.Errorf("openapi.json: %s %s (%d): %s\n%s", method, path, r.Code, m, r.Raw)
	}
}

// A path pattern must reach its route's requests, or nothing would be checked.
func TestOpenAPIFindsTheRouteOfARequest(t *testing.T) {
	d := openAPIMap(t)
	for url, want := range map[string]string{
		"/v1/blocks/latest": "/v1/blocks/{height}", "/v1/accounts/0xaa/keys?keyId=1": "/v1/accounts/{address}/keys",
		"/v1/accounts/0xaa": "/v1/accounts/{address}", "/v1/missing": "", "/v1/health": "/v1/health",
	} {
		if got := describedPath(d, "GET", url); got != want {
			t.Errorf("%s: %q, want %q", url, got, want)
		}
	}
}

func TestOpenAPIIsServed(t *testing.T) {
	e := newEnv(t, Config{})
	r := httptest.NewRequest("GET", "/v1/openapi.json", nil)
	r.Header.Set("Origin", "https://tool.example")
	w := httptest.NewRecorder()
	e.h.ServeHTTP(w, r)
	if w.Code != 200 || w.Header().Get("Content-Type") != "application/json" ||
		w.Header().Get("Access-Control-Allow-Origin") != "*" || w.Body.String() != string(openAPIDoc) {
		t.Fatalf("%d %v", w.Code, w.Header())
	}
	if r := e.get("/v1/network", "Origin", "https://tool.example"); r.Header.Get("Access-Control-Allow-Origin") != "" {
		t.Fatal("another route answers any origin")
	}
}
