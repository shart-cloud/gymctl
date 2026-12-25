package mcpserver

import (
	"context"
	"errors"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"gymctl/internal/learner"
)

// AddLearnerTools is enabled only by explicit consent on the stdio server.
// Only the derived report crosses the boundary. Storage errors may include paths.
//
// plan, when not nil, answers "what should this learner practise next" for a
// track; gym_lesson returns it beside the next step when a track is given.
func AddLearnerTools(srv *mcp.Server, read func(context.Context, string) (learner.Report, error), plan func(ctx context.Context, track string) (any, error)) {
	type lessonArgs struct {
		Exercise string `json:"exercise,omitempty" jsonschema:"Restrict the next step to this exercise"`
		Track    string `json:"track,omitempty" jsonschema:"Also return the skill plan for this track (for example gx-ia): every skill in teaching order with status, reason, prerequisites and where to practise it"`
	}
	mcp.AddTool(srv, &mcp.Tool{Name: "gym_lesson", Description: "Preview what to practise next without starting or grading it. Without a track it returns the next focused step from field evidence. With a track it returns {next, plan}: plan orders the track's skills from the pack's prerequisite graph, per-skill evidence, due reviews and weak telemetry topics, and plan.next is the skill to teach now."}, func(ctx context.Context, _ *mcp.CallToolRequest, a lessonArgs) (*mcp.CallToolResult, any, error) {
		r, err := read(ctx, a.Exercise)
		if err != nil {
			return errorResult(errors.New("learner evidence unavailable; check the exercise, active exam and local learner state")), nil, nil
		}
		if a.Track == "" || plan == nil {
			return jsonResult(r.Next), nil, nil
		}
		skills, err := plan(ctx, a.Track)
		if err != nil {
			return errorResult(err), nil, nil
		}
		return jsonResult(map[string]any{"next": r.Next, "plan": skills}), nil, nil
	})
	type skillArgs struct {
		Skill string `json:"skill" jsonschema:"Skill name from gym_skills"`
	}
	mcp.AddTool(srv, &mcp.Tool{Name: "gym_skill_assess", Description: "Assess one skill from recorded first tries, transfer across settings and delayed review evidence."}, func(ctx context.Context, _ *mcp.CallToolRequest, a skillArgs) (*mcp.CallToolResult, any, error) {
		r, err := read(ctx, "")
		if err == nil {
			for _, s := range r.Skills {
				if s.Name != a.Skill {
					continue
				}
				stage := "no independent pass recorded"
				switch {
				case len(s.Due) > 0:
					stage = "review due"
				case len(s.Reviewed) > 0:
					stage = "delayed review passed"
				case len(s.FirstTry) > 1:
					stage = "first tries in multiple settings"
				case len(s.FirstTry) == 1:
					stage = "first try in one setting"
				}
				return jsonResult(map[string]any{"evidence": s, "stage": stage}), nil, nil
			}
		}
		return errorResult(errors.New("skill unavailable; check gym_skills")), nil, nil
	})
	type args struct {
		Exercise string `json:"exercise,omitempty" jsonschema:"Restrict evidence and recommendations to this exercise"`
	}
	for _, tool := range []struct {
		name, description string
		selectData        func(learner.Report) any
	}{
		{"gym_learner", "Inspect field skills, prerequisites, practice evidence and reflection questions.", func(r learner.Report) any { r.Sessions = nil; return r }},
		{"gym_teaching_memory", "Inspect prompt and demo outcomes by exercise over the last ten sessions. Associations alone do not demonstrate causation.", func(r learner.Report) any { return r.Teaching }},
		{"gym_session_review", "Review the most recent remembered session, recurring patterns and the next practice decision.", func(r learner.Report) any {
			review := map[string]any{"next": r.Next, "remembered": len(r.Sessions) > 0}
			if len(r.Sessions) > 0 {
				latest := r.Sessions[0]
				review["latest"] = latest
				review["teaching"] = r.Teaching[latest.Exercise]
				review["reflection"] = r.Reflections[latest.Exercise]
			}
			return review
		}},
		{"gym_intervention", "Recommend a teaching strategy for the planner’s next step without running it.", func(r learner.Report) any {
			move := "wait"
			if s := r.Next; s != nil {
				switch s.Kind {
				case "review", "resume":
					move = "let the learner attempt independently"
				case "foundation":
					move = "isolate the prerequisite"
				case "repeat":
					move = "ask for a prediction on fresh data"
				case "transfer":
					move = "apply the technique in a different setting"
				case "reflect":
					move = "ask the reflection question"
				default:
					move = "establish an independent baseline"
				}
			}
			result := map[string]any{"move": move, "step": r.Next}
			if s := r.Next; s != nil && s.Kind != "review" && s.Kind != "resume" {
				result["teaching"] = r.Teaching[s.Exercise]
			}
			return result
		}},
		{"gym_history", "Read saved session counts, newest first. Nonzero exits can be intentional.", func(r learner.Report) any { return r.Sessions }},
		{"gym_skills", "Read field skill relationships and distinct exercise evidence for first tries and delayed reviews.", func(r learner.Report) any { return r.Skills }},
	} {
		mcp.AddTool(srv, &mcp.Tool{Name: tool.name, Description: tool.description}, func(ctx context.Context, _ *mcp.CallToolRequest, a args) (*mcp.CallToolResult, any, error) {
			r, err := read(ctx, a.Exercise)
			if err != nil {
				return errorResult(errors.New("learner evidence unavailable; check the exercise, active exam and local learner state")), nil, nil
			}
			return jsonResult(tool.selectData(r)), nil, nil
		})
	}
}
