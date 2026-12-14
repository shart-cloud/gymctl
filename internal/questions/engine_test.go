package questions

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoadSelectAndGradeQuestions(t *testing.T) {
	dir := t.TempDir()
	bank := `apiVersion: gym.jerry.io/v1
kind: QuestionBank
metadata:
  name: test-bank
  track: gx-ia
questions:
  - id: q-mcq-1
    type: mcq
    objective: "1.1"
    exercise: gx-ia-tls-decrypt-001
    prompt: "Which key log format does Wireshark read for TLS 1.3?"
    choices:
      - key: A
        text: "PEM private key"
      - key: B
        text: "NSS SSLKEYLOGFILE"
    answer: B
    explanation: "PFS ciphers require per-session traffic secrets from SSLKEYLOGFILE."
  - id: q-viva-1
    type: viva
    objective: "6.1"
    exercise: gx-ia-stimulus-response-001
    prompt: "How do you distinguish an open TCP port teardown RST from a closed-port RST/ACK?"
    rubric:
      - "Inspect tcp.flags (0x014 RST/ACK from target vs bare RST from scanner)"
      - "Check direction (target -> scanner vs scanner -> target)"
`
	if err := os.WriteFile(filepath.Join(dir, "gx-ia.yaml"), []byte(bank), 0o644); err != nil {
		t.Fatal(err)
	}

	pool, err := LoadFromDirs([]string{dir})
	if err != nil {
		t.Fatalf("LoadFromDirs: %v", err)
	}
	if len(pool) != 2 {
		t.Fatalf("expected 2 questions, got %d", len(pool))
	}

	picked := Select(pool, SelectOptions{Exercise: "gx-ia-tls-decrypt-001", Count: 1, Seed: 42})
	if len(picked) != 1 || picked[0].ID != "q-mcq-1" {
		t.Fatalf("expected exercise-anchored q-mcq-1, got %+v", picked)
	}

	if ok, _ := GradeDeterministic(picked[0], "b"); !ok {
		t.Fatalf("expected case-insensitive B to pass MCQ")
	}
	if ok, _ := GradeDeterministic(picked[0], "A"); ok {
		t.Fatalf("expected A to fail MCQ")
	}
}
