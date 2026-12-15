package learning

import (
	"fmt"
	"strings"
	"time"

	"gymctl/internal/exam"
	"gymctl/internal/scenario"
)

// FilterScaffold excludes scaffolded exercises unless includeScaffold is true.
// Nil exercise entries are always skipped.
func FilterScaffold(entries []scenario.CatalogEntry, includeScaffold bool) []scenario.CatalogEntry {
	filtered := make([]scenario.CatalogEntry, 0, len(entries))
	for _, entry := range entries {
		if entry.Exercise == nil {
			continue
		}
		if !includeScaffold && scenario.IsScaffold(entry.Exercise) {
			continue
		}
		filtered = append(filtered, entry)
	}
	return filtered
}

// ResolveScope converts a target string (exam ID, track name, or empty for all tracks)
// into a deterministic Scope.
//
// When strictTrack is true (e.g. explicit `gymctl next --track <value>`), exact
// catalog track matches take precedence over multi-track exam expansion; if an exam
// definition also exists for that ID (such as `gx-ia`, `cks`, or `sec503`), its
// domain model is retained while restricting candidates to the requested track.
// If no exercise literally matches that track name, strictTrack falls back to the
// exam definition when present (e.g. `--track cka`).
//
// When strictTrack is false (e.g. `readiness`, `practice`, or profile `practice.target`),
// exam definitions take precedence over track names, matching existing readiness semantics.
func ResolveScope(target string, entries []scenario.CatalogEntry, examDef *exam.Definition, strictTrack bool) (Scope, bool) {
	target = strings.TrimSpace(target)
	if target == "" {
		return Scope{
			Name:       "All Tracks",
			PassingPct: 70,
		}, true
	}

	hasTrackMatch := false
	for _, entry := range entries {
		if entry.Exercise != nil && strings.EqualFold(strings.TrimSpace(entry.Exercise.Metadata.Track), target) {
			hasTrackMatch = true
			break
		}
	}

	if strictTrack && hasTrackMatch {
		scope := Scope{
			Target:     target,
			Name:       strings.ToUpper(target),
			Tracks:     []string{target},
			PassingPct: 70,
		}
		if examDef != nil {
			defCopy := *examDef
			scope.Exam = &defCopy
			if defCopy.PassingScorePercent > 0 {
				scope.PassingPct = defCopy.PassingScorePercent
			}
		}
		return scope, true
	}

	if examDef != nil {
		defCopy := *examDef
		passing := defCopy.PassingScorePercent
		if passing <= 0 {
			passing = 70
		}
		return Scope{
			Target:     defCopy.ID,
			Name:       defCopy.Name,
			Exam:       &defCopy,
			PassingPct: passing,
		}, true
	}

	if hasTrackMatch {
		return Scope{
			Target:     target,
			Name:       strings.ToUpper(target),
			Tracks:     []string{target},
			PassingPct: 70,
		}, true
	}

	return Scope{
		Target:     target,
		Name:       strings.ToUpper(target),
		Tracks:     []string{target},
		PassingPct: 70,
	}, false
}

// MatchesScope reports whether ex belongs to scope.
func MatchesScope(ex *scenario.Exercise, scope Scope) bool {
	if ex == nil {
		return false
	}
	if len(scope.Tracks) > 0 {
		track := strings.ToLower(strings.TrimSpace(ex.Metadata.Track))
		for _, allowed := range scope.Tracks {
			if track == strings.ToLower(strings.TrimSpace(allowed)) {
				return true
			}
		}
		return false
	}
	if scope.Exam != nil {
		return MatchesExamTrack(ex, *scope.Exam)
	}
	return true
}

// MatchesExamTrack reports whether ex belongs to one of def's tracks.
func MatchesExamTrack(ex *scenario.Exercise, def exam.Definition) bool {
	if ex == nil {
		return false
	}
	track := strings.ToLower(strings.TrimSpace(ex.Metadata.Track))
	if len(def.AllowedTracks) > 0 {
		for _, allowed := range def.AllowedTracks {
			if track == strings.ToLower(strings.TrimSpace(allowed)) {
				return true
			}
		}
		return false
	}
	if def.TrackPrefix == "" {
		return true
	}
	return strings.HasPrefix(track, strings.ToLower(def.TrackPrefix))
}

// ClassifyDomain maps an exercise into a domain name for the given exam definition.
func ClassifyDomain(ex *scenario.Exercise, def exam.Definition) string {
	if strings.HasPrefix(strings.ToLower(def.ID), "gx-") || strings.EqualFold(def.ID, "sec503") {
		return classifyGXDomain(ex, def)
	}
	if strings.EqualFold(def.ID, "cks") {
		return classifyCKSDomain(ex, def)
	}
	return classifyCKADomain(ex)
}

func classifyGXDomain(ex *scenario.Exercise, def exam.Definition) string {
	if ex == nil || len(def.Domains) == 0 {
		return ""
	}
	if ex.Metadata.GXObjective == "" {
		return def.Domains[0].Name
	}
	if id, ok := def.AliasDomainID(ex.Metadata.Track, ex.Metadata.GXObjective); ok {
		return def.DomainNameByID(id)
	}
	domainID := strings.Split(ex.Metadata.GXObjective, ".")[0]
	return def.DomainNameByID(domainID)
}

func classifyCKSDomain(ex *scenario.Exercise, def exam.Definition) string {
	if ex == nil || len(def.Domains) == 0 {
		return ""
	}
	tags := make(map[string]bool, len(ex.Spec.Tags))
	for _, tag := range ex.Spec.Tags {
		tags[strings.ToLower(strings.TrimSpace(tag))] = true
	}
	for _, domain := range def.Domains {
		tag := "cks-" + domain.ID
		if tags[tag] {
			return domain.Name
		}
	}
	return def.Domains[0].Name
}

func classifyCKADomain(ex *scenario.Exercise) string {
	const (
		ckaDomainTroubleshooting = "Troubleshooting"
		ckaDomainClusterArch     = "Cluster Architecture"
		ckaDomainServicesNet     = "Services and Networking"
		ckaDomainWorkloads       = "Workloads and Scheduling"
		ckaDomainStorage         = "Storage"
	)

	if ex == nil {
		return ckaDomainTroubleshooting
	}

	tags := make([]string, 0, len(ex.Spec.Tags))
	for _, t := range ex.Spec.Tags {
		tags = append(tags, strings.ToLower(strings.TrimSpace(t)))
	}
	has := func(values ...string) bool {
		for _, t := range tags {
			for _, v := range values {
				if t == v {
					return true
				}
			}
		}
		return false
	}

	track := strings.ToLower(strings.TrimSpace(ex.Metadata.Track))
	switch track {
	case "k8s-admin":
		return ckaDomainClusterArch
	case "k8s-storage":
		return ckaDomainStorage
	case "k8s-networking":
		return ckaDomainServicesNet
	case "k8s-troubleshooting":
		return ckaDomainTroubleshooting
	case "k8s-workloads", "k8s-autoscaling":
		return ckaDomainWorkloads
	}

	if has("storage", "pvc", "pv", "storageclass", "volume", "statefulset", "access-mode", "reclaim") {
		return ckaDomainStorage
	}
	if has("networking", "service-discovery", "dns", "coredns", "networkpolicy", "ingress", "gateway", "service") {
		return ckaDomainServicesNet
	}
	if has("troubleshooting", "cluster-components", "nodes") {
		return ckaDomainTroubleshooting
	}
	if has("rbac", "etcd", "kubeadm", "cluster-admin", "upgrade", "psa", "crd", "operator", "kubeconfig") {
		return ckaDomainClusterArch
	}
	if has("resources", "scheduling", "workloads", "autoscaling", "hpa", "vpa", "jobs", "cronjob", "probes", "configmap") || track == "k8s-fundamentals" {
		return ckaDomainWorkloads
	}

	return ckaDomainTroubleshooting
}

// EstimatedMinutes parses an exercise's estimatedTime string (e.g. "20m", "1h"),
// defaulting to 25 minutes when absent or unparseable.
func EstimatedMinutes(raw string) int {
	raw = strings.TrimSpace(strings.ToLower(raw))
	if raw == "" {
		return 25
	}
	if d, err := time.ParseDuration(raw); err == nil {
		mins := int(d.Minutes())
		if mins > 0 {
			return mins
		}
	}
	var n int
	if _, err := fmt.Sscanf(raw, "%dm", &n); err == nil && n > 0 {
		return n
	}
	if _, err := fmt.Sscanf(raw, "%dh", &n); err == nil && n > 0 {
		return n * 60
	}
	return 25
}

// CompareCurriculumOrder compares two exercises by canonical curriculum progression:
// (track, week, order, name).
func CompareCurriculumOrder(a, b *scenario.Exercise) int {
	if a == nil && b == nil {
		return 0
	}
	if a == nil {
		return -1
	}
	if b == nil {
		return 1
	}
	if a.Metadata.Track != b.Metadata.Track {
		return strings.Compare(a.Metadata.Track, b.Metadata.Track)
	}
	if a.Metadata.Week != b.Metadata.Week {
		if a.Metadata.Week < b.Metadata.Week {
			return -1
		}
		return 1
	}
	if a.Metadata.Order != b.Metadata.Order {
		if a.Metadata.Order < b.Metadata.Order {
			return -1
		}
		return 1
	}
	return strings.Compare(a.Metadata.Name, b.Metadata.Name)
}
