package mcp

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func call(t *testing.T, root string, lines ...string) []map[string]any {
	t.Helper()
	var out bytes.Buffer
	if err := Serve(strings.NewReader(strings.Join(lines, "\n")), &out, root); err != nil {
		t.Fatal(err)
	}
	var res []map[string]any
	for d := json.NewDecoder(&out); d.More(); {
		var m map[string]any
		if err := d.Decode(&m); err != nil {
			t.Fatal(err)
		}
		res = append(res, m)
	}
	return res
}

func tool(name string, args map[string]any) string {
	b, _ := json.Marshal(obj{"jsonrpc": "2.0", "id": 1, "method": "tools/call", "params": obj{"name": name, "arguments": args}})
	return string(b)
}

func TestProtocol(t *testing.T) {
	r := call(t, "",
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18"}}`,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		`{"jsonrpc":"2.0","id":"x","method":"tools/list"}`,
		`{"jsonrpc":"2.0","id":3,"method":"nope"}`,
		`not json`)
	if len(r) != 4 {
		t.Fatalf("%d replies, want 4 (none for the notification)", len(r))
	}
	if v := r[0]["result"].(map[string]any)["protocolVersion"]; v != "2025-06-18" {
		t.Errorf("version %v", v)
	}
	if n := len(r[1]["result"].(map[string]any)["tools"].([]any)); n != 5 || r[1]["id"] != "x" {
		t.Errorf("%d tools, id %v", n, r[1]["id"])
	}
	if r[2]["error"] == nil || r[3]["error"] == nil {
		t.Error("bad requests must return errors")
	}
}

func TestTools(t *testing.T) {
	root := t.TempDir()
	outside := filepath.Join(t.TempDir(), "secret.txt")
	for p, s := range map[string]string{filepath.Join(root, "a.txt"): "a\u200bb", outside: "x"} {
		if err := os.WriteFile(p, []byte(s), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	result := func(name string, args map[string]any) (map[string]any, bool) {
		r := call(t, root, tool(name, args))[0]["result"].(map[string]any)
		s, _ := r["structuredContent"].(map[string]any)
		return s, r["isError"] == true
	}
	if s, bad := result("clean_text", obj{"text": "a\u200bb"}); bad || s["text"] != "ab" {
		t.Errorf("clean_text: %v", s)
	}
	if s, bad := result("inspect_file", obj{"path": "a.txt"}); bad || len(s["findings"].([]any)) != 1 {
		t.Errorf("inspect_file: %v", s)
	}
	if _, bad := result("clean_file", obj{"path": "a.txt"}); bad {
		t.Error("clean_file failed")
	}
	if b, _ := os.ReadFile(filepath.Join(root, "a.clean.txt")); string(b) != "ab" {
		t.Errorf("clean copy holds %q", b)
	}
	if _, bad := result("clean_file", obj{"path": "a.txt"}); !bad {
		t.Error("an existing file must not be overwritten")
	}
	_ = os.Symlink(outside, filepath.Join(root, "link.txt"))
	for _, p := range []string{outside, "../" + filepath.Base(filepath.Dir(outside)) + "/secret.txt", "link.txt"} {
		if _, bad := result("inspect_file", obj{"path": p}); !bad {
			t.Errorf("%s escaped the root", p)
		}
	}
}
