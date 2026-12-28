package ctlcmd

import (
	"bytes"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestRunVerifyInputs(t *testing.T) {
	dir := t.TempDir()
	write := func(name, data string) string {
		file := filepath.Join(dir, name)
		if err := os.WriteFile(file, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
		return file
	}
	valid := write("valid", "{}")
	for _, tc := range []struct {
		name, id, scene, file, business string
		want                            int
	}{
		{"invalid ID", "../run", "deploy", valid, "release", exitUsage},
		{"empty scene", "run_1", "", valid, "release", exitUsage},
		{"leading space", "run_1", " deploy", valid, "release", exitUsage},
		{"trailing space", "run_1", "deploy ", valid, "release", exitUsage},
		{"empty business", "run_1", "deploy", valid, "", exitUsage},
		{"invalid business", "run_1", "deploy", valid, "bad\nid", exitUsage},
		{"empty path", "run_1", "deploy", "", "release", exitUsage},
		{"unreadable", "run_1", "deploy", filepath.Join(dir, "missing"), "release", exitUsage},
		{"too large", "run_1", "deploy", write("large", strings.Repeat(" ", 256<<10)+"{}"), "release", exitUsage},
		{"array", "run_1", "deploy", write("array", "[]"), "release", exitServerRejected},
		{"multiple", "run_1", "deploy", write("multiple", "{}{}"), "release", exitServerRejected},
		{"duplicate", "run_1", "deploy", write("duplicate", `{"x":1,"x":2}`), "release", exitServerRejected},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var out bytes.Buffer
			err := runNormalized([]string{"--format", "json", "run", "verify", tc.id,
				"--server", "http://127.0.0.1:1", "--scene", tc.scene, "--change-set-file", tc.file,
				"--business-id", tc.business}, &out)
			if commandExitCode(err) != tc.want || out.Len() != 0 {
				t.Fatalf("want exit %d, got output=%s error=%v", tc.want, out.String(), err)
			}
		})
	}
}

func TestRunVerify(t *testing.T) {
	const change = `{"items":[1,5],"id":9007199254740993}`
	const expected = `{ "id":9007199254740993, "items":[1,5] }`
	const valid = `{"id":"run_1","sceneKey":"deploy","businessId":"release","changeSet":` + change +
		`,"status":"FINISHED","result":"PASS","decision":"ALLOW","extra":true,"decisionExpiresAt":4102444800}`
	for _, tc := range []struct {
		name, from, to string
	}{
		{"allow", "", ""},
		{"optional business", "", ""},
		{"id", "run_1", "run_2"},
		{"scene", "deploy", "refund"},
		{"business", "release", "other"},
		{"boolean", "[1,5]", "[true,5]"},
		{"float", "[1,5]", "[1,5.0]"},
		{"order", "[1,5]", "[5,1]"},
		{"precision", "9007199254740993", "9007199254740992"},
		{"extra key", change, `{"items":[1,5],"id":9007199254740993,"x":null}`},
		{"null", change, "null"},
		{"array", change, "[]"},
		{"status", "FINISHED", "OPEN"},
		{"result", "PASS", "BLOCKED"},
		{"decision", "ALLOW", "DENY"},
		{"missing", `,"decisionExpiresAt":4102444800`, ""},
		{"expired", "4102444800", "1"},
		{"now", "4102444800", strconv.FormatInt(time.Now().Unix(), 10)},
		{"fraction", "4102444800", "4102444800.0"},
		{"string", "4102444800", `"4102444800"`},
		{"bool expiry", "4102444800", "true"},
		{"null expiry", "4102444800", "null"},
		{"overflow", "4102444800", "9223372036854775808"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			response := strings.Replace(valid, tc.from, tc.to, 1)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				switch r.URL.Path {
				case "/api/v1alpha1/meta/capabilities":
					fmt.Fprint(w, testCapabilitiesResponse)
				case "/runtime/v1alpha1/runs/run_1":
					fmt.Fprint(w, response)
				default:
					t.Errorf("unexpected path %s", r.URL.Path)
				}
			}))
			defer server.Close()
			file := filepath.Join(t.TempDir(), "change.json")
			if err := os.WriteFile(file, []byte(expected), 0600); err != nil {
				t.Fatal(err)
			}
			args := []string{"--format", "json", "run", "verify", "run_1", "--server", server.URL, "--scene", "deploy", "--change-set-file", file}
			if tc.name != "optional business" {
				args = append(args, "--business-id", "release")
			}
			var out bytes.Buffer
			err := runNormalized(args, &out)
			if tc.from == "" {
				if err != nil || strings.TrimSpace(out.String()) != valid {
					t.Fatalf("output=%s error=%v", out.String(), err)
				}
			} else if commandExitCode(err) != exitServerRejected || out.Len() != 0 {
				t.Fatalf("expected rejection, got output=%s error=%v", out.String(), err)
			}
		})
	}
}
