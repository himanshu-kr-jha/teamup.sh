package feeds

// One thread per change (stage 3): which events belong to one change, and
// where that change has got to. Both are worked out from cards alone; the
// posting that uses them is in thread.go.

import (
	"slices"
	"strconv"
	"strings"
	"time"
)

// Change is where the change a thread follows has got to: the badge on the
// thread's first message. Only that message's stored card has one.
type Change struct {
	Stage  string    `json:"stage"`  // one of the Stage constants
	Status string    `json:"status"` // the badge's colour, one of the statuses
	Event  string    `json:"event"`  // the event that decided it
	Title  string    `json:"title"`  // that event's title
	At     time.Time `json:"at"`     // when that event happened
}

// Stages of a change.
const (
	StagePending    = "pending"
	StageBuilt      = "built"
	StageScanned    = "scanned"
	StageDeployed   = "deployed"
	StageRolledBack = "rolled_back"
	StageFailed     = "failed"
	StageMerged     = "merged"
	StageClosed     = "closed"
)

// ThreadKeys are what an event joins a thread on, most telling first: its
// pull request, its commits, and its version. Two events of a conversation
// with a key in common are one change. The test button's event, and an event
// with nothing to join on, has none.
func ThreadKeys(c Card) []string {
	if c.Event == EventTest {
		return nil
	}
	var keys []string
	add := func(k string) {
		if k != "" && !slices.Contains(keys, k) {
			keys = append(keys, cut(k, maxThreadKey))
		}
	}
	if c.Code != nil && c.Code.Number > 0 && c.Code.Repository != "" {
		add("pull:" + c.Code.Provider + "/" + strings.ToLower(c.Code.Repository) + "#" + strconv.Itoa(c.Code.Number))
	}
	project := strings.ToLower(c.Project)
	// A rollback belongs to the release it took back, which is its previous
	// version. Its commit, if it names one, is the release it went back to.
	if strings.HasPrefix(c.Event, "rollback.") {
		if project != "" && c.Previous != "" {
			add("version:" + project + "@" + plainVersion(c.Previous))
		}
		return keys
	}
	if isCommit(c.Commit) {
		add("commit:" + strings.ToLower(c.Commit))
	}
	if c.Code != nil && isCommit(c.Code.MergeCommit) {
		add("commit:" + strings.ToLower(c.Code.MergeCommit))
	}
	// Images are often tagged with the commit they were built from.
	if c.Image != nil && looksLikeCommit(c.Image.Tag) {
		add("commit:" + strings.ToLower(c.Image.Tag))
	}
	if looksLikeCommit(c.Version) {
		add("commit:" + strings.ToLower(c.Version))
	}
	if project != "" && c.Version != "" {
		add("version:" + project + "@" + plainVersion(c.Version))
	}
	return keys
}

// maxThreadKey is the longest key, as feed_thread_keys allows.
const maxThreadKey = 300

// minCommit is the shortest commit that is read as one: what git shows.
const minCommit = 7

// isCommit says whether s is a commit: 7 to 64 hexadecimal characters.
func isCommit(s string) bool {
	if len(s) < minCommit || len(s) > 64 {
		return false
	}
	for _, r := range s {
		if !isHex(r) {
			return false
		}
	}
	return true
}

// looksLikeCommit says whether a tag or a version is a commit: 7 to 40
// hexadecimal characters with a letter among them, so a build number or a
// date is not taken for one.
func looksLikeCommit(s string) bool {
	if len(s) > 40 || !isCommit(s) {
		return false
	}
	return strings.ContainsAny(strings.ToLower(s), "abcdef")
}

func isHex(r rune) bool {
	return r >= '0' && r <= '9' || r >= 'a' && r <= 'f' || r >= 'A' && r <= 'F'
}

// plainVersion is a version without the "v" of a tag: "v1.4.2" is "1.4.2".
func plainVersion(v string) string {
	if len(v) > 1 && (v[0] == 'v' || v[0] == 'V') && v[1] >= '0' && v[1] <= '9' {
		return v[1:]
	}
	return v
}

// keysMatch says whether two keys are one change: the same key, or two
// commits one of which starts with the other, a short commit and its full one.
func keysMatch(a, b string) bool {
	if a == b {
		return true
	}
	const commit = "commit:"
	if !strings.HasPrefix(a, commit) || !strings.HasPrefix(b, commit) {
		return false
	}
	return strings.HasPrefix(a, b) || strings.HasPrefix(b, a)
}

// move is what one event says about its change: a step, and the stage it
// reached ("" for a step that stopped without getting anywhere).
type move struct {
	step, stage, status string
	rank                int
	index               int
	card                Card
}

// Ranks: how far along a change a stage is.
const (
	rankCode   = 0
	rankBuild  = 1
	rankScan   = 2
	rankDeploy = 3
)

// moveOf reads an event as a step of its change, if it is one.
func moveOf(c Card) (move, bool) {
	pipeline := c.Source
	if c.Pipeline != nil && c.Pipeline.Name != "" {
		pipeline = c.Pipeline.Name
	}
	image := ""
	if c.Image != nil {
		image = c.Image.Repository
	}
	m := func(step, stage string, rank int) (move, bool) {
		return move{step: step, stage: stage, status: stageStatus(stage, c), rank: rank, card: c}, true
	}
	switch c.Event {
	case "build.queued", "build.started", "build.running":
		return m("build:"+pipeline, StagePending, rankBuild)
	case "build.done":
		return m("build:"+pipeline, StageBuilt, rankBuild)
	case "build.failed", "task.failed":
		return m("build:"+pipeline, StageFailed, rankBuild)
	case "build.cancelled":
		return m("build:"+pipeline, "", rankBuild)
	case "image.pushed":
		return m("image:"+image, StageBuilt, rankBuild)
	case "scan.done":
		return m("scan:"+image, StageScanned, rankScan)
	case "scan.failed":
		return m("scan:"+image, StageFailed, rankScan)
	case "scan.stopped":
		return m("scan:"+image, "", rankScan)
	case "replication.failed":
		return m("replication", StageFailed, rankScan)
	case "replication.done":
		return m("replication", "", rankScan)
	case "deploy.booked", "deploy.started":
		return m("deploy:"+c.Environment, StagePending, rankDeploy)
	case "deploy.done":
		return m("deploy:"+c.Environment, StageDeployed, rankDeploy)
	case "deploy.failed", "rollback.failed":
		return m("deploy:"+c.Environment, StageFailed, rankDeploy)
	case "rollback.done":
		return m("deploy:"+c.Environment, StageRolledBack, rankDeploy)
	case "pull.merged":
		return m("pull", StageMerged, rankCode)
	case "pull.closed":
		return m("pull", StageClosed, rankCode)
	case "pull.reopened":
		return m("pull", StagePending, rankCode)
	}
	if c.Status == StatusFailure {
		return m("other:"+c.Event, StageFailed, rankCode)
	}
	return move{}, false
}

// stageStatus is a stage's colour. A scan says its own: amber when it found
// High or Critical vulnerabilities.
func stageStatus(stage string, c Card) string {
	switch stage {
	case StagePending:
		return StatusPending
	case StageFailed:
		return StatusFailure
	case StageClosed:
		return StatusCancelled
	case StageScanned:
		if c.Status == StatusWarning {
			return StatusWarning
		}
	}
	return StatusSuccess
}

// stands says whether a stage holds the badge until its own step moves
// again: a failure, and a rollback.
func stands(stage string) bool { return stage == StageFailed || stage == StageRolledBack }

// succeeded says whether a stage is the change getting further.
func succeeded(stage string) bool {
	return stage == StageBuilt || stage == StageScanned || stage == StageDeployed
}

// ChangeOf is where a change has got to, from the cards of its thread: nil
// when none of them moved it.
//
// The events are read in the order they happened, and each step keeps only
// its latest move. A failure or a rollback stands until its own step moves
// again, or a step further along the change succeeds after it; while one
// stands, the most recent standing one is the badge. Otherwise the badge is
// the most recent move.
func ChangeOf(cards []Card) *Change {
	ordered := slices.Clone(cards)
	slices.SortStableFunc(ordered, func(a, b Card) int { return a.OccurredAt.Compare(b.OccurredAt) })

	steps := map[string]move{}
	for i, c := range ordered {
		if m, ok := moveOf(c); ok {
			m.index = i
			steps[m.step] = m
		}
	}
	var standing, latest *move
	for _, m := range steps {
		if m.stage == "" {
			continue
		}
		if latest == nil || m.index > latest.index {
			latest = &m
		}
		if !stands(m.stage) || overruled(m, steps) {
			continue
		}
		if standing == nil || m.index > standing.index {
			standing = &m
		}
	}
	decided := latest
	if standing != nil {
		decided = standing
	}
	if decided == nil {
		return nil
	}
	return &Change{
		Stage:  decided.stage,
		Status: decided.status,
		Event:  decided.card.Event,
		Title:  decided.card.Title,
		At:     decided.card.OccurredAt,
	}
}

// overruled says whether a step further along the change succeeded after m.
func overruled(m move, steps map[string]move) bool {
	for _, other := range steps {
		if other.index > m.index && other.rank > m.rank && succeeded(other.stage) {
			return true
		}
	}
	return false
}
