package mcpserver

import (
	"context"
	"sort"
	"sync"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// ExamGate is implemented by a backend that knows when a strict exam is
// running. StrictExamLock returns the refusal to send for the named tool, or
// nil when no strict exam is active.
type ExamGate interface {
	StrictExamLock(ctx context.Context, tool string) error
}

// strictExamTools is the allow-list of tools that still answer during a
// strict exam. Every other tool, including any added later, is refused by
// the server before its handler runs. The tools listed here must not teach,
// hint, quiz or reveal a verdict while the exam is active:
//
//   - gym_context, gym_exercises, gym_objectives and gym_readiness only read
//     briefs and progress recorded before the exam;
//   - gym_answer_submit saves answers for an exam question and grades nothing;
//   - gym_check reports "saved; graded when the exam is submitted" for an
//     exam question, without verdicts, and refuses any other exercise.
var strictExamTools = map[string]bool{
	"gym_context":       true,
	"gym_exercises":     true,
	"gym_objectives":    true,
	"gym_readiness":     true,
	"gym_answer_submit": true,
	"gym_check":         true,
}

// StrictExamTools lists the tools that stay available during a strict exam.
func StrictExamTools() []string {
	names := make([]string, 0, len(strictExamTools))
	for name := range strictExamTools {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// unserialisedTools read the live terminal or render UI and never touch
// learner state, so a slow grading call does not hold them up (and
// gym_terminal_wait, which blocks for up to 15 seconds, holds nothing up).
var unserialisedTools = map[string]bool{
	"gym_terminal_snapshot": true,
	"gym_terminal_wait":     true,
	"gym_terminal_suggest":  true,
	"gym_ui":                true,
}

// guardTools wraps every tool call of the server. The SDK dispatches calls
// concurrently, and the backend works on process-wide learner settings, so
// calls that touch learner state run one at a time. While a strict exam is
// active a tool outside strictExamTools is refused here, whatever it does.
func guardTools(backend Backend) mcp.Middleware {
	var mu sync.Mutex
	gate, _ := backend.(ExamGate)
	return func(next mcp.MethodHandler) mcp.MethodHandler {
		return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
			if method != "tools/call" {
				return next(ctx, method, req)
			}
			name := ""
			if params, ok := req.GetParams().(*mcp.CallToolParamsRaw); ok && params != nil {
				name = params.Name
			}
			if !unserialisedTools[name] {
				mu.Lock()
				defer mu.Unlock()
			}
			if gate != nil && !strictExamTools[name] {
				if err := gate.StrictExamLock(ctx, name); err != nil {
					return errorResult(err), nil
				}
			}
			return next(ctx, method, req)
		}
	}
}
