package checks

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"testing"

	"gymctl/internal/scenario"
)

func TestRunAnswerChecks(t *testing.T) {
	ws := t.TempDir()
	keyDir := t.TempDir()

	// Create a recovered binary in the workspace.
	binContent := []byte("recovered-agent-payload")
	if err := os.MkdirAll(filepath.Join(ws, "extracted"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ws, "extracted", "agent.bin"), binContent, 0o644); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(binContent)
	wantHash := hex.EncodeToString(sum[:])

	keyJSON := `{
		"decryptable_sessions": 3,
		"beacon_interval": 60,
		"open_tcp_ports": [22, 80, 443],
		"sessions": [
			{"label": "portal-login", "password": "P@ss=With=Equals!"},
			{"label": "cdn-download", "download_sha256": "` + wantHash + `"}
		],
		"undecryptable_sni": "cdn.Example.COM"
	}`
	keyPath := filepath.Join(keyDir, "answer-key.json")
	if err := os.WriteFile(keyPath, []byte(keyJSON), 0o600); err != nil {
		t.Fatal(err)
	}

	tol := 5.0
	ex := &scenario.Exercise{
		Metadata: scenario.ExerciseMeta{Name: "test-answers"},
		Spec: scenario.ExerciseSpec{
			Answers: &scenario.AnswerSpec{
				File:   "answer.txt",
				Format: "kv",
				Fields: []scenario.AnswerField{
					{Key: "decryptable_sessions", Type: "int", Expect: &scenario.AnswerExpect{FromKey: ".decryptable_sessions"}},
					{Key: "portal_password", Type: "string", Expect: &scenario.AnswerExpect{FromKey: `.sessions[] | select(.label=="portal-login") | .password`}},
					{Key: "beacon_interval", Type: "number", Tolerance: &tol, Expect: &scenario.AnswerExpect{FromKey: ".beacon_interval"}},
					{Key: "open_tcp_ports", Type: "set", Expect: &scenario.AnswerExpect{FromKey: ".open_tcp_ports"}},
					{Key: "undecryptable_sni", Type: "string", CaseInsensitive: true, Expect: &scenario.AnswerExpect{FromKey: ".undecryptable_sni"}},
					{Key: "recovered_binary", Type: "file_sha256", FilePath: "extracted/agent.bin", Expect: &scenario.AnswerExpect{FromKey: `.sessions[] | select(.label=="cdn-download") | .download_sha256`}},
				},
			},
		},
	}

	// Passing answers (out-of-order set, value within tolerance, password containing '=', mixed-case SNI).
	goodAnswers := `# student findings
decryptable_sessions=3
portal_password=P@ss=With=Equals!
beacon_interval=57
open_tcp_ports=443, 22, 80
undecryptable_sni=cdn.example.com
`
	if err := os.WriteFile(filepath.Join(ws, "answer.txt"), []byte(goodAnswers), 0o644); err != nil {
		t.Fatal(err)
	}

	results, allPassed := RunAnswerChecks(ex, ws, keyPath)
	if !allPassed {
		t.Fatalf("expected all checks to pass, got %+v", results)
	}

	// Failing case: out of tolerance + wrong password -> must fail without leaking expected answer.
	badAnswers := `decryptable_sessions=3
portal_password=wrong
beacon_interval=40
open_tcp_ports=22,80
undecryptable_sni=cdn.example.com
`
	if err := os.WriteFile(filepath.Join(ws, "answer.txt"), []byte(badAnswers), 0o644); err != nil {
		t.Fatal(err)
	}
	results, allPassed = RunAnswerChecks(ex, ws, keyPath)
	if allPassed {
		t.Fatalf("expected checks to fail on wrong answers")
	}
	if results[1].Passed || results[2].Passed || results[3].Passed {
		t.Fatalf("expected portal_password, beacon_interval, and open_tcp_ports to fail: %+v", results)
	}
}

func TestIntAnswerAcceptsHex(t *testing.T) {
	field := scenario.AnswerField{Key: "ip_id", Type: "int", Expect: &scenario.AnswerExpect{FromKey: ".ip_id"}}
	tests := []struct {
		name  string
		key   any
		value string
		want  bool
	}{
		{name: "hex against numeric key", key: float64(53972), value: "0xd2d4", want: true},
		{name: "upper hex", key: float64(53972), value: "0XD2D4", want: true},
		{name: "decimal still passes", key: float64(53972), value: "53972", want: true},
		{name: "hex string key, decimal answer", key: "0xd2d4", value: "53972", want: true},
		{name: "wrong hex", key: float64(53972), value: "0xd2d5", want: false},
		{name: "unprefixed hex is not a number", key: float64(53972), value: "d2d4", want: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			key := map[string]any{"ip_id": tt.key}
			if got := CheckTypedAnswer(field, tt.value, key); got != tt.want {
				t.Fatalf("CheckTypedAnswer(%q) = %t, want %t", tt.value, got, tt.want)
			}
		})
	}
}
