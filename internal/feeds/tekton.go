package feeds

import (
	"encoding/json"
	"strings"
	"time"
)

// Tekton reports every PipelineRun, TaskRun and CustomRun as a binary-mode
// CloudEvent of type dev.tekton.event.<resource>.<phase>.v1, with the whole
// run object as data: {"pipelineRun": {...}}, {"taskRun": {...}} or
// {"customRun": {...}}.

type tektonRun struct {
	Metadata struct {
		Name        string            `json:"name"`
		Labels      map[string]string `json:"labels"`
		Annotations map[string]string `json:"annotations"`
	} `json:"metadata"`
	Spec struct {
		PipelineRef *struct {
			Name string `json:"name"`
		} `json:"pipelineRef"`
		TaskRef *struct {
			Name string `json:"name"`
		} `json:"taskRef"`
		Params []struct {
			Name  string          `json:"name"`
			Value json.RawMessage `json:"value"`
		} `json:"params"`
	} `json:"spec"`
	Status struct {
		Conditions []struct {
			Type    string `json:"type"`
			Reason  string `json:"reason"`
			Message string `json:"message"`
		} `json:"conditions"`
		StartTime      *time.Time `json:"startTime"`
		CompletionTime *time.Time `json:"completionTime"`
		Steps          []struct {
			Name       string `json:"name"`
			Terminated *struct {
				ExitCode int `json:"exitCode"`
			} `json:"terminated"`
		} `json:"steps"`
	} `json:"status"`
}

// tektonCancelled are the Succeeded condition's reasons that mean a run was
// cancelled or stopped. Tekton has no cancelled event: such a run arrives as
// failed.
var tektonCancelled = map[string]bool{
	"Cancelled": true, "PipelineRunCancelled": true, "CancelledRunFinally": true,
	"StoppedRunFinally": true, "PipelineRunStopped": true, "TaskRunCancelled": true,
}

var tektonPhases = map[string]string{
	"queued": "queued", "started": "started", "running": "running", "unknown": "running",
	"successful": "done", "failed": "failed",
}

// readTekton reads a Tekton run's event. Other Tekton events, such as
// Triggers', are not claimed and read as any CloudEvent.
func readTekton(ev cloudEvent, f *Feed) (Card, bool) {
	parts := strings.Split(strings.TrimPrefix(ev.Type, "dev.tekton.event."), ".")
	if len(parts) < 2 {
		return Card{}, false
	}
	resource, phase := parts[0], parts[1]
	var family, key string
	switch resource {
	case "pipelinerun":
		family, key = "build", "pipelineRun"
	case "taskrun":
		family, key = "task", "taskRun"
	case "customrun", "run":
		family, key = "task", "customRun"
	default:
		return Card{}, false
	}

	var data map[string]json.RawMessage
	_ = json.Unmarshal(ev.Data, &data)
	raw := data[key]
	if raw == nil && key == "customRun" {
		raw = data["run"]
	}
	var r tektonRun
	_ = json.Unmarshal(raw, &r)
	L, A := r.Metadata.Labels, r.Metadata.Annotations
	params := map[string]string{}
	for _, p := range r.Spec.Params {
		var s string
		if json.Unmarshal(p.Value, &s) == nil {
			params[p.Name] = s
		}
	}
	param := func(names ...string) string {
		for _, n := range names {
			if v := strings.TrimSpace(params[n]); v != "" {
				return v
			}
		}
		return ""
	}

	var reason, message string
	for _, c := range r.Status.Conditions {
		if c.Type == "Succeeded" {
			reason, message = c.Reason, c.Message
		}
	}
	verb, known := tektonPhases[phase]
	switch {
	case !known:
		verb = phase
	case verb == "failed" && tektonCancelled[reason]:
		verb = "cancelled"
	}

	pipeline := &Pipeline{Run: r.Metadata.Name, Name: first(L["tekton.dev/pipeline"])}
	if pipeline.Name == "" && r.Spec.PipelineRef != nil {
		pipeline.Name = r.Spec.PipelineRef.Name
	}
	runName := pipeline.Name
	if family == "task" {
		pipeline.Task = first(L["tekton.dev/pipelineTask"], L["tekton.dev/task"])
		if pipeline.Task == "" && r.Spec.TaskRef != nil {
			pipeline.Task = r.Spec.TaskRef.Name
		}
		runName = pipeline.Task
		for _, s := range r.Status.Steps {
			if s.Terminated != nil && s.Terminated.ExitCode != 0 {
				pipeline.Step = s.Name
				break
			}
		}
	}

	card := Card{
		Source:   "tekton",
		Event:    family + "." + verb,
		Text:     message,
		Pipeline: pipeline,
		Project:  first(L["teamup.dev/project"], feedProject(f), L["app.kubernetes.io/part-of"], runName, r.Metadata.Name),
		Commit: first(L["pipelinesascode.tekton.dev/sha"], A["pipelinesascode.tekton.dev/sha"],
			param("revision", "git-revision", "commit", "commit-sha", "git-sha", "sha")),
		Branch:     first(A["pipelinesascode.tekton.dev/branch"], L["pipelinesascode.tekton.dev/branch"], param("branch", "git-branch")),
		Version:    param("version", "image-tag", "tag"),
		URL:        first(A["teamup.dev/url"], A["pipelinesascode.tekton.dev/log-url"]),
		OccurredAt: parseTime(ev.Time),
	}
	if s, c := r.Status.StartTime, r.Status.CompletionTime; s != nil && c != nil && !c.Before(*s) {
		d := int(c.Sub(*s) / time.Second)
		card.DurationSeconds = &d
	}
	return card, true
}

// first is the first value that is not blank.
func first(values ...string) string {
	for _, v := range values {
		if v = strings.TrimSpace(v); v != "" {
			return v
		}
	}
	return ""
}
