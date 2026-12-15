package cli

import (
	"strings"

	"github.com/spf13/cobra"

	"gymctl/internal/config"
	internalexam "gymctl/internal/exam"
	"gymctl/internal/practice"
	"gymctl/internal/progress"
	"gymctl/internal/termemu"
)

// cockpitAvailable reports whether this build embeds a terminal; tests stub it.
var cockpitAvailable = termemu.Available

// practiceCockpit is the launch mode when no --cockpit flag is given: the
// profile or config setting, else the cockpit whenever this build has it.
func practiceCockpit(p config.PracticeConfig) bool {
	if p.Cockpit != nil {
		return *p.Cockpit
	}
	return cockpitAvailable()
}

// rootLaunch is what bare `gymctl` opens instead of the dashboard.
type rootLaunch struct {
	command string
	build   func() *cobra.Command
	args    []string
}

// pickRootLaunch sends bare `gymctl` straight into the cockpit when the
// cockpit is the launch mode and there is work in progress: the unfinished
// practice item, the exam in progress, or the current exercise unless it was
// completed or stopped. Anything else (or unreadable state) leaves it on the dashboard,
// which reports the problem.
func pickRootLaunch() (rootLaunch, bool) {
	gymDir, err := resolveGymDir()
	if err != nil {
		return rootLaunch{}, false
	}
	resolved, err := config.ResolvePractice(gymDir, "")
	if err != nil || !practiceCockpit(resolved.Practice) {
		return rootLaunch{}, false
	}

	if sess, err := practice.Load(gymDir); err == nil && sess.Active() {
		if practiceItemOpen(sess) {
			return rootLaunch{command: "gymctl resume --cockpit", build: newResumeCmd, args: []string{"--cockpit"}}, true
		}
		return rootLaunch{}, false
	}
	if s, err := internalexam.LoadActiveSession(gymDir); err == nil && s != nil {
		return rootLaunch{command: "gymctl cockpit", build: newCockpitCmd}, true
	}
	name, err := loadCurrentExercise()
	if err != nil || currentExerciseClosed(name) {
		return rootLaunch{}, false
	}
	return rootLaunch{command: "gymctl cockpit " + name, build: newCockpitCmd, args: []string{name}}, true
}

// practiceItemOpen reports whether resume would reopen the session's current
// item rather than refuse because it already passed.
func practiceItemOpen(sess *practice.Session) bool {
	item, err := sess.Current()
	if err != nil {
		return false
	}
	if item.LaunchedAt == "" {
		return true
	}
	file, err := loadSessionProgress(sess)
	if err != nil {
		return false
	}
	_, verified := practice.Verify(*item, file)
	return !verified
}

// currentExerciseClosed reports whether the learner finished or stopped the
// current exercise, so bare gymctl should not reopen it.
func currentExerciseClosed(name string) bool {
	path, err := resolveProgressFile()
	if err != nil {
		return false
	}
	file, err := progress.Load(path)
	if err != nil || file == nil {
		return false
	}
	status := file.Exercises[name].Status
	return strings.EqualFold(status, "completed") || strings.EqualFold(status, "stopped")
}

// runRootLaunch hands off to the chosen command the way the dashboard does.
func runRootLaunch(cmd *cobra.Command, launch rootLaunch) error {
	ColorDim.Fprintf(cmd.OutOrStdout(), "→ %s\n", launch.command)
	sub := launch.build()
	sub.SilenceErrors, sub.SilenceUsage = true, true
	sub.SetOut(cmd.OutOrStdout())
	sub.SetErr(cmd.ErrOrStderr())
	sub.SetIn(cmd.InOrStdin())
	sub.SetArgs(launch.args)
	return sub.ExecuteContext(cmd.Context())
}
