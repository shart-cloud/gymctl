package cli

import (
	"fmt"

	"github.com/spf13/cobra"

	"gymctl/internal/practice"
)

type resumeOptions struct {
	cockpit bool
}

func newResumeCmd() *cobra.Command {
	opts := &resumeOptions{}
	cmd := &cobra.Command{
		Use:   "resume",
		Short: "Reopen the current exercise of your unfinished practice session",
		Long: `Reopen the exercise under the practice session cursor with the session's
profile, learner-state file and launch mode (cockpit or standard).

Resume never advances: once ` + "`gymctl check`" + ` passes, run ` + "`gymctl practice --next`" + `.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return runResume(cmd, opts)
		},
	}
	cmd.Flags().BoolVar(&opts.cockpit, "cockpit", false, "Override the session's launch mode for this run")
	return cmd
}

func runResume(cmd *cobra.Command, opts *resumeOptions) error {
	gymDir, sess, err := loadActivePractice()
	if err != nil {
		return err
	}
	if err := adoptSessionSettings(cmd, sess, ""); err != nil {
		return err
	}
	item, err := sess.Current()
	if err != nil {
		return err
	}
	if item.LaunchedAt != "" {
		file, err := loadSessionProgress(sess)
		if err != nil {
			return err
		}
		if _, ok := practice.Verify(*item, file); ok {
			return fmt.Errorf("%s is already verified in practice session %s; move on with `gymctl practice --next`", item.Exercise, sess.ID)
		}
	}
	cockpit := sess.Cockpit
	if cmd.Flags().Changed("cockpit") {
		cockpit = opts.cockpit
	}
	return openCurrentItem(cmd, gymDir, sess, cockpit)
}
