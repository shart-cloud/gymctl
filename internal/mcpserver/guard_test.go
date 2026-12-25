package mcpserver

import (
	"context"
	"errors"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"gymctl/internal/learner"
	"gymctl/internal/questions"
)

const lockMessage = "strict exam zz-1 is active"

// examBackend is a fakeBackend that can be put under a strict exam, and that
// notices two calls running at once.
type examBackend struct {
	*fakeBackend
	locked   atomic.Bool
	inFlight atomic.Int32
	overlaps atomic.Int32
	calls    atomic.Int32
}

func (b *examBackend) StrictExamLock(_ context.Context, tool string) error {
	if b.locked.Load() {
		return errors.New(lockMessage + " — the " + tool + " tool is locked")
	}
	return nil
}

// work stands for a handler that reads and writes learner state.
func (b *examBackend) work() {
	b.calls.Add(1)
	if b.inFlight.Add(1) > 1 {
		b.overlaps.Add(1)
	}
	time.Sleep(2 * time.Millisecond)
	b.inFlight.Add(-1)
}

func (b *examBackend) GradeCheck(ctx context.Context, name string) (*CheckSummary, error) {
	b.work()
	return b.RunCheck(ctx, name)
}

// connectAll builds a server with every tool gymctl can register: the core
// tools and those of --teach, --learner and the terminal hooks.
func connectAll(t *testing.T, backend *examBackend) toolSession {
	t.Helper()
	ctx := context.Background()
	srv := New("test", backend)
	AddTerminalHooks(srv, func() (string, error) { return t.TempDir(), nil }, nil)
	AddTeachingTools(srv, func(context.Context, string, TeachRequest) (any, error) {
		backend.work()
		return map[string]string{"ok": "taught"}, nil
	})
	AddLearnerTools(srv, func(context.Context, string) (learner.Report, error) {
		backend.work()
		return learner.Report{}, nil
	}, nil)
	t1, t2 := mcp.NewInMemoryTransports()
	if _, err := srv.Connect(ctx, t1, nil); err != nil {
		t.Fatalf("server connect: %v", err)
	}
	client := mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "1.0"}, nil)
	session, err := client.Connect(ctx, t2, nil)
	if err != nil {
		t.Fatalf("client connect: %v", err)
	}
	t.Cleanup(func() { _ = session.Close() })
	return toolSession{t: t, session: session}
}

func (s toolSession) toolNames() []string {
	s.t.Helper()
	listed, err := s.session.ListTools(context.Background(), nil)
	if err != nil {
		s.t.Fatalf("ListTools: %v", err)
	}
	names := make([]string, 0, len(listed.Tools))
	for _, tool := range listed.Tools {
		names = append(names, tool.Name)
	}
	sort.Strings(names)
	return names
}

// TestStrictExamLocksEveryToolNotAllowListed walks every registered tool. A
// tool is either named on the strict-exam allow-list or it refuses while a
// strict exam is active, so a tool added later is locked until someone
// decides, here and in strictExamTools, that it is safe.
func TestStrictExamLocksEveryToolNotAllowListed(t *testing.T) {
	backend := &examBackend{fakeBackend: &fakeBackend{pool: testPool()}}
	s := connectAll(t, backend)
	names := s.toolNames()
	if len(names) < 20 {
		t.Fatalf("only %d tools registered; the enumeration is not seeing the whole server: %v", len(names), names)
	}

	// The allow-list is spelled out here as well: changing it is a decision
	// about exam integrity, not a side effect of adding a tool.
	allowed := map[string]bool{
		"gym_context":       true,
		"gym_exercises":     true,
		"gym_objectives":    true,
		"gym_readiness":     true,
		"gym_answer_submit": true,
		"gym_check":         true,
	}
	if got := StrictExamTools(); len(got) != len(allowed) {
		t.Fatalf("strict-exam allow-list is %v, want exactly %v", got, allowed)
	}
	registered := map[string]bool{}
	for _, name := range names {
		registered[name] = true
	}
	for _, name := range StrictExamTools() {
		if !allowed[name] {
			t.Errorf("%s is on the strict-exam allow-list but not expected there", name)
		}
		if !registered[name] {
			t.Errorf("allow-listed tool %s is not registered", name)
		}
	}

	backend.locked.Store(true)
	for _, name := range names {
		t.Run(name, func(t *testing.T) {
			before := backend.calls.Load()
			res, err := s.session.CallTool(context.Background(), &mcp.CallToolParams{Name: name, Arguments: map[string]any{}})
			if err != nil {
				t.Fatalf("CallTool: %v", err)
			}
			text := res.Content[0].(*mcp.TextContent).Text
			refused := res.IsError && strings.Contains(text, lockMessage)
			switch {
			case allowed[name] && refused:
				t.Fatalf("allow-listed tool was locked: %s", text)
			case !allowed[name] && !refused:
				t.Fatalf("tool answered during a strict exam without being on the allow-list: %s", text)
			case !allowed[name] && backend.calls.Load() != before:
				t.Fatal("the tool's handler ran although the call was refused")
			}
		})
	}

	// With the exam over, nothing is refused for that reason.
	backend.locked.Store(false)
	for _, name := range names {
		if name == "gym_terminal_wait" {
			continue // waits for a cockpit that is not running
		}
		res, err := s.session.CallTool(context.Background(), &mcp.CallToolParams{Name: name, Arguments: map[string]any{}})
		if err != nil {
			t.Fatalf("CallTool(%s): %v", name, err)
		}
		if text := res.Content[0].(*mcp.TextContent).Text; strings.Contains(text, lockMessage) {
			t.Errorf("%s is still locked outside an exam: %s", name, text)
		}
	}
}

// TestToolCallsThatTouchLearnerStateRunOneAtATime guards the backend's
// process-wide learner settings: the SDK dispatches calls concurrently, so
// the server must not let a check, a teaching call and a learner read overlap.
func TestToolCallsThatTouchLearnerStateRunOneAtATime(t *testing.T) {
	backend := &examBackend{fakeBackend: &fakeBackend{}}
	s := connectAll(t, backend)
	calls := []struct {
		name string
		args map[string]any
	}{
		{"gym_check", map[string]any{}},
		{"gym_learning_plan", map[string]any{"track": "gx-ia"}},
		{"gym_activity_check", map[string]any{"workspace": "/w"}},
		{"gym_learner", map[string]any{}},
	}
	var wg sync.WaitGroup
	for i := range 40 {
		c := calls[i%len(calls)]
		wg.Go(func() {
			res, err := s.session.CallTool(context.Background(), &mcp.CallToolParams{Name: c.name, Arguments: c.args})
			if err != nil || res.IsError {
				t.Errorf("%s: %+v %v", c.name, res, err)
			}
		})
	}
	wg.Wait()
	if got := backend.calls.Load(); got != 40 {
		t.Fatalf("%d backend calls ran, want 40", got)
	}
	if n := backend.overlaps.Load(); n != 0 {
		t.Fatalf("%d tool calls overlapped inside the backend", n)
	}
}

// TestRecordCoachingRefusesServerGradedQuestions closes the route around
// gym_question_answer: the bank decides whether a question is graded by
// gymctl, not the questions this session happens to remember.
func TestRecordCoachingRefusesServerGradedQuestions(t *testing.T) {
	backend := &fakeBackend{pool: testPool()}
	s := connect(t, backend)
	pass := func(id string) (string, bool) {
		return s.call("gym_record_coaching", map[string]any{"questionId": id, "passed": true, "score": 100})
	}

	// Drawn, answered wrongly (which drops it from the session), then claimed.
	s.draw(map[string]any{"type": "mcq"})
	if text, isErr := s.call("gym_question_answer", map[string]any{"questionId": "q-mcq", "answer": "A"}); isErr {
		t.Fatalf("gym_question_answer: %s", text)
	}
	if len(backend.recordedQuiz) != 1 || backend.recordedQuiz[0].Passed {
		t.Fatalf("the wrong answer should be the only record: %+v", backend.recordedQuiz)
	}
	if text, isErr := pass("q-mcq"); !isErr || !strings.Contains(text, "graded by gymctl") {
		t.Fatalf("an answered mcq was recorded as passed by the agent: %s", text)
	}
	// Never drawn in this session.
	if text, isErr := pass("q-short"); !isErr || !strings.Contains(text, "graded by gymctl") {
		t.Fatalf("an undrawn short_answer was recorded as passed by the agent: %s", text)
	}
	// A restarted server has drawn nothing at all.
	restarted := connect(t, backend)
	if text, isErr := restarted.call("gym_record_coaching", map[string]any{"questionId": "q-mcq", "passed": true, "score": 100, "type": "viva"}); !isErr {
		t.Fatalf("a restarted server recorded an mcq pass: %s", text)
	}
	if len(backend.recordedQuiz) != 1 {
		t.Fatalf("a refused recording reached tutor state: %+v", backend.recordedQuiz)
	}

	// Rubric-judged questions are still the agent's to record, drawn or not,
	// and an undrawn bank question keeps the bank's metadata.
	if text, isErr := restarted.call("gym_record_coaching", map[string]any{"questionId": "q-twist", "passed": true, "score": 70}); isErr {
		t.Fatalf("recording an undrawn counterfactual: %s", text)
	}
	if text, isErr := restarted.call("gym_record_coaching", map[string]any{"questionId": "own-viva", "passed": true}); isErr {
		t.Fatalf("recording an agent-written viva: %s", text)
	}
	if len(backend.recordedQuiz) != 3 {
		t.Fatalf("records = %+v, want the failure and two rubric verdicts", backend.recordedQuiz)
	}
	if twist := backend.recordedQuiz[1]; twist.Type != "counterfactual" || twist.Objective != "1.1" || twist.Track != "gx-ia" {
		t.Errorf("undrawn bank question lost its metadata: %+v", twist)
	}
}

// unreadableBanks fails every bank lookup.
type unreadableBanks struct{ *fakeBackend }

func (unreadableBanks) FindQuestion(context.Context, string) (questions.Question, bool, error) {
	return questions.Question{}, false, errors.New("bank.yaml: permission denied")
}

// A bank that cannot be read must not be taken as "not in a bank".
func TestRecordCoachingFailsClosedWhenBanksAreUnreadable(t *testing.T) {
	backend := &fakeBackend{}
	s := connect(t, unreadableBanks{backend})
	text, isErr := s.call("gym_record_coaching", map[string]any{"questionId": "q-mcq", "passed": true})
	if !isErr || !strings.Contains(text, "could not be read") || len(backend.recordedQuiz) != 0 {
		t.Fatalf("recording went ahead without knowing the question's type: %s / %+v", text, backend.recordedQuiz)
	}
}
