package cli

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"gymctl/internal/scenario"
	"gymctl/internal/statefile"
)

// An exercise's typed answers live in one file in its workspace, and several
// gymctl processes write it during a session: `gymctl answer --set`,
// `gymctl grade`, the cockpit and coach-deck forms, `/answers key=value` and
// the tutor's gym_answer_submit. Every one of them saves through
// saveAnswerChanges, which holds the workspace's answers lock while it
// re-reads the file, applies only the fields that writer changed and replaces
// the file atomically. Two writers at once therefore both keep their fields,
// and a writer killed mid-save leaves the old file, never a truncated one.

// answersLockPath is the lock that guards a workspace's answers. It lives in
// the gym directory, not in the workspace: archiving and resets move or
// delete everything in a workspace, and a lock file that moves stops
// guarding anything.
func answersLockPath(workDir string) (string, error) {
	gymDir, err := resolveGymDir()
	if err != nil {
		return "", err
	}
	abs, err := filepath.Abs(workDir)
	if err != nil {
		return "", err
	}
	// Every process must derive the same lock for the same workspace: before
	// and after the directory exists, and whether it is reached through
	// ~/.gym/workdir or through the directory that link points to once
	// workspaces have been relocated. A workspace under the workdir root is
	// therefore named by its path below that root.
	key := resolveExistingPath(abs)
	root := filepath.Join(gymDir, "workdir")
	for _, candidate := range [][2]string{{root, abs}, {resolveExistingPath(root), key}} {
		if rel, err := filepath.Rel(candidate[0], candidate[1]); err == nil && filepath.IsLocal(rel) {
			key = filepath.Join("workdir", rel)
			break
		}
	}
	sum := sha256.Sum256([]byte(filepath.ToSlash(key)))
	return filepath.Join(gymDir, "locks", fmt.Sprintf("answers-%s-%x.lock", filepath.Base(abs), sum[:6])), nil
}

// resolveExistingPath resolves the symbolic links in the part of path that
// exists, and keeps the rest as written.
func resolveExistingPath(path string) string {
	for cur := path; ; cur = filepath.Dir(cur) {
		if real, err := filepath.EvalSymlinks(cur); err == nil {
			if rel, err := filepath.Rel(cur, path); err == nil {
				return filepath.Join(real, rel)
			}
			return path
		}
		if cur == filepath.Dir(cur) {
			return path
		}
	}
}

// lockWorkspaceAnswers takes the answers lock of a workspace. Writers hold
// it for one save; archiving a workspace holds it while files move, so an
// answer is never written into a file that is on its way to an archive.
func lockWorkspaceAnswers(workDir string) (unlock func(), err error) {
	path, err := answersLockPath(workDir)
	if err != nil {
		return nil, err
	}
	return statefile.LockFile(context.Background(), path, "the answers in "+workDir)
}

// saveAnswerChanges is the one writer of an answers file. changes holds only
// the fields this writer set; an empty value clears a field. Fields it does
// not name keep whatever is on disk at the moment of the save.
func saveAnswerChanges(exercise, workDir, path, format string, fields []scenario.AnswerField, changes map[string]string) error {
	if err := examSubmissionGuard(exercise); err != nil {
		return err
	}
	unlock, err := lockWorkspaceAnswers(workDir)
	if err != nil {
		return err
	}
	defer unlock()
	// Replace the file a link points to, not the link.
	if target, err := filepath.EvalSymlinks(path); err == nil {
		path = target
	}
	values := readAnswerValues(path, format)
	for key, value := range changes {
		if strings.TrimSpace(value) == "" {
			delete(values, key)
			continue
		}
		values[key] = value
	}
	data, err := encodeAnswerValues(format, fields, values)
	if err != nil {
		return err
	}
	if err := statefile.WriteAtomic(path, data, 0o644); err != nil {
		return fmt.Errorf("save answers: %w", err)
	}
	return nil
}

// answerChanges returns what a writer changed between the answers it read
// and the answers it wants saved: new and edited fields with their values,
// and fields it removed or emptied as "".
func answerChanges(before, after map[string]string) map[string]string {
	changes := map[string]string{}
	for key, value := range after {
		if strings.TrimSpace(value) != strings.TrimSpace(before[key]) {
			changes[key] = value
		}
	}
	for key, value := range before {
		if _, kept := after[key]; !kept && strings.TrimSpace(value) != "" {
			changes[key] = ""
		}
	}
	return changes
}

// encodeAnswerValues renders an answers file: key=value lines in field
// order, or a JSON object. Empty values are left out.
func encodeAnswerValues(format string, fields []scenario.AnswerField, values map[string]string) ([]byte, error) {
	if strings.EqualFold(strings.TrimSpace(format), "json") {
		clean := map[string]string{}
		for k, v := range values {
			if strings.TrimSpace(v) != "" {
				clean[k] = strings.TrimSpace(v)
			}
		}
		data, err := json.MarshalIndent(clean, "", "  ")
		if err != nil {
			return nil, err
		}
		return append(data, '\n'), nil
	}
	var b strings.Builder
	written := map[string]bool{}
	for _, f := range fields {
		if f.Type == "file_sha256" {
			continue
		}
		if val, ok := values[f.Key]; ok && val != "" {
			fmt.Fprintf(&b, "%s=%s\n", f.Key, val)
			written[f.Key] = true
		}
	}
	// Keys no field declares are kept, in a stable order.
	for _, k := range slices.Sorted(maps.Keys(values)) {
		if !written[k] && values[k] != "" {
			fmt.Fprintf(&b, "%s=%s\n", k, values[k])
		}
	}
	return []byte(b.String()), nil
}

// answerBases remembers, per answers file, what loadExerciseAnswers last
// returned in this process. The answer forms load, apply the learner's
// edits and hand saveExerciseAnswers the whole set; the difference from what
// they loaded is what they changed, and only that is written.
var answerBases = struct {
	sync.Mutex
	byPath map[string]map[string]string
}{byPath: map[string]map[string]string{}}

func loadExerciseAnswers(ex *scenario.Exercise, dir string) map[string]string {
	if ex.Spec.Answers == nil {
		return nil
	}
	path := resolveAnswerPath(ex, dir)
	values := readAnswerValues(path, ex.Spec.Answers.Format)
	answerBases.Lock()
	answerBases.byPath[path] = maps.Clone(values)
	answerBases.Unlock()
	return values
}

// saveExerciseAnswers saves a form's answers. values is the whole set as the
// form sees it; the fields that differ from the form's last load are merged
// onto the file under its lock (see saveAnswerChanges), so a field another
// process saved in the meantime is kept. A field the form does not hold is
// never cleared; an empty value clears one.
func saveExerciseAnswers(ex *scenario.Exercise, dir string, values map[string]string) error {
	a := ex.Spec.Answers
	if a == nil {
		return fmt.Errorf("this exercise uses checks only")
	}
	path := resolveAnswerPath(ex, dir)
	answerBases.Lock()
	base, loaded := answerBases.byPath[path]
	answerBases.Unlock()
	changes := maps.Clone(values)
	if loaded {
		for key, value := range values {
			if strings.TrimSpace(value) == strings.TrimSpace(base[key]) {
				delete(changes, key)
			}
		}
	}
	if err := saveAnswerChanges(ex.Metadata.Name, dir, path, a.Format, a.Fields, changes); err != nil {
		return err
	}
	answerBases.Lock()
	answerBases.byPath[path] = maps.Clone(values)
	answerBases.Unlock()
	return nil
}
