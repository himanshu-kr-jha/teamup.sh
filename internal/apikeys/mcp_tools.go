package apikeys

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/teamup/teamup/internal/integrations"
)

// The tools, written for an agent: each description says what the tool does,
// what it takes and where it stops. Their input schemas are generated from the
// types below, with the allowed values added, and the SDK checks every call
// against them before a tool runs.

var (
	statuses   = []any{"todo", "in_progress", "in_review", "done", "blocked"}
	priorities = []any{"low", "medium", "high", "urgent"}
	taskTypes  = []any{"task", "bug", "story", "epic", "subtask"}
	mineAs     = []any{"assigned", "created", "added", "all"}
)

// ── inputs ────────────────────────────────────────────────────────────────

type noInput struct{}

type listMineInput struct {
	As     string `json:"as,omitempty" jsonschema:"Which of your tasks: assigned to you (the default), created by you, ones you were added to, or all of them."`
	Status string `json:"status,omitempty" jsonschema:"Only tasks in this status."`
	Limit  int    `json:"limit,omitempty" jsonschema:"How many tasks at most, 1 to 100. The default is 50."`
}

type searchInput struct {
	Query      string `json:"query,omitempty" jsonschema:"Words to find in task titles or keys, every one of them in any order. Leave it out to list tasks by the other filters."`
	Status     string `json:"status,omitempty" jsonschema:"Only tasks in this status."`
	ProjectID  string `json:"projectId,omitempty" jsonschema:"Only tasks of this project (its id, from list_projects)."`
	AssigneeID string `json:"assigneeId,omitempty" jsonschema:"Only tasks assigned to this person (their id, from list_assignable_people or a task)."`
	LabelID    string `json:"labelId,omitempty" jsonschema:"Only tasks with this label (its id, from list_labels)."`
	Limit      int    `json:"limit,omitempty" jsonschema:"How many tasks at most, 1 to 100. The default is 25."`
}

type taskInput struct {
	Task string `json:"task" jsonschema:"The task's key, such as PHO-12, or its id (a UUID)."`
}

type blockedOnInput struct {
	Note   string `json:"note,omitempty" jsonschema:"What the task is waiting for, in a sentence. Up to 1000 characters."`
	UserID string `json:"userId,omitempty" jsonschema:"The person it waits on (their id)."`
	TaskID string `json:"taskId,omitempty" jsonschema:"The task it waits on (its id)."`
}

type createInput struct {
	Title       string          `json:"title" jsonschema:"A short title, up to 500 characters."`
	Description string          `json:"description,omitempty" jsonschema:"The details, in Markdown."`
	ProjectID   string          `json:"projectId,omitempty" jsonschema:"The project it belongs to (its id, from list_projects). Without one the task gets a TASK-n key."`
	AssigneeID  string          `json:"assigneeId,omitempty" jsonschema:"Who does it (their id, from list_assignable_people). You may assign yourself, or anybody on a team you manage."`
	Status      string          `json:"status,omitempty" jsonschema:"Where it starts. The default is todo."`
	Priority    string          `json:"priority,omitempty" jsonschema:"The default is medium."`
	Type        string          `json:"type,omitempty" jsonschema:"The kind of work. The default is task."`
	DueDate     string          `json:"dueDate,omitempty" jsonschema:"When it is due, as YYYY-MM-DD or an RFC 3339 time."`
	StartDate   string          `json:"startDate,omitempty" jsonschema:"When work starts, as YYYY-MM-DD or an RFC 3339 time."`
	LabelIDs    []string        `json:"labelIds,omitempty" jsonschema:"Labels to put on it (their ids, from list_labels)."`
	BlockedOn   *blockedOnInput `json:"blockedOn,omitempty" jsonschema:"What it is blocked on. Only with status blocked."`
}

type updateInput struct {
	Task        string          `json:"task" jsonschema:"The task's key, such as PHO-12, or its id (a UUID)."`
	Title       string          `json:"title,omitempty" jsonschema:"A new title."`
	Description *string         `json:"description,omitempty" jsonschema:"A new description, in Markdown. An empty string clears it."`
	Status      string          `json:"status,omitempty" jsonschema:"A new status. Moving it out of blocked clears what it was blocked on."`
	Priority    string          `json:"priority,omitempty" jsonschema:"A new priority."`
	Type        string          `json:"type,omitempty" jsonschema:"A new kind of work."`
	AssigneeID  *string         `json:"assigneeId,omitempty" jsonschema:"Who does it now (their id). An empty string leaves it unassigned."`
	DueDate     *string         `json:"dueDate,omitempty" jsonschema:"A new due date, YYYY-MM-DD or RFC 3339. An empty string clears it."`
	StartDate   *string         `json:"startDate,omitempty" jsonschema:"A new start date, YYYY-MM-DD or RFC 3339. An empty string clears it."`
	ProjectID   string          `json:"projectId,omitempty" jsonschema:"Move it into this project (its id). It gets the project's next key and keeps its old key in its history."`
	BlockedOn   *blockedOnInput `json:"blockedOn,omitempty" jsonschema:"What it is blocked on. Only while its status is, or becomes, blocked."`
	AddLabels   []string        `json:"addLabelIds,omitempty" jsonschema:"Labels to add (their ids, from list_labels)."`
	RemoveLabel []string        `json:"removeLabelIds,omitempty" jsonschema:"Labels to take off (their ids)."`
}

type commentInput struct {
	Task string `json:"task" jsonschema:"The task's key, such as PHO-12, or its id (a UUID)."`
	Text string `json:"text" jsonschema:"The comment, in Markdown. Mention somebody with @ and the part of their email before the @."`
}

type linkInput struct {
	Task         string `json:"task" jsonschema:"The task's key, such as PHO-12, or its id (a UUID)."`
	RepositoryID string `json:"repositoryId,omitempty" jsonschema:"Start the task's branch on this repository (its id, from this tool's repositories). Leave it out to only read."`
	Base         string `json:"base,omitempty" jsonschema:"The branch to start from. The default is the repository's default branch."`
}

// ── tools ─────────────────────────────────────────────────────────────────

func addTools(s *mcp.Server, m *MCP) {
	read := &mcp.ToolAnnotations{ReadOnlyHint: true, IdempotentHint: true, OpenWorldHint: ptr(false)}
	write := &mcp.ToolAnnotations{DestructiveHint: ptr(false), OpenWorldHint: ptr(false)}

	mcp.AddTool(s, &mcp.Tool{
		Name:        "whoami",
		Title:       "Who am I",
		Annotations: read,
		Description: "Says whose API key this is: the person everything is done as, their organization, and the key's name, access (read or write) and expiry. Takes nothing.",
	}, bounded(m, m.whoami))

	mcp.AddTool(s, &mcp.Tool{
		Name:        "list_projects",
		Title:       "List projects",
		Annotations: read,
		Description: "Lists the organization's projects: id, key (the prefix of its tasks' keys, such as PHO), name, description, open task count and connected code repositories. Takes nothing. Use a project's id to create or search tasks in it.",
	}, bounded(m, m.listProjects))

	mcp.AddTool(s, &mcp.Tool{
		Name:        "list_my_tasks",
		Title:       "List my tasks",
		Annotations: read,
		Description: "Lists the key owner's own tasks: those assigned to them by default, or those they created, were added to, or all. Optionally only one status. Answers each task's key, title, status, priority, assignee, project, due date and labels; use get_task for its description and comments. At most 100.",
		InputSchema: schema[listMineInput](map[string][]any{"as": mineAs, "status": statuses}, limits{"limit": {1, 100}}),
	}, bounded(m, m.listMine))

	mcp.AddTool(s, &mcp.Tool{
		Name:        "search_tasks",
		Title:       "Search tasks",
		Annotations: read,
		Description: "Finds tasks of the organization whose title or key contains every one of the query words, optionally narrowed by status, project, assignee or label; with no query it lists by the filters alone. Every member may read every task of the organization. Answers each task's key, title, status, priority, assignee, project, due date and labels. At most 100, 25 by default; narrow the search rather than paging.",
		InputSchema: schema[searchInput](map[string][]any{"status": statuses}, limits{"limit": {1, 100}}),
	}, bounded(m, m.search))

	mcp.AddTool(s, &mcp.Tool{
		Name:        "get_task",
		Title:       "Get a task",
		Annotations: read,
		Description: "Reads one task in full: its fields, description, what it is blocked on, labels, every comment, the 20 most recent changes in its history, and the branches, pull requests and commits linked to it, with a link to open it in TeamUp. Takes the task's key (PHO-12) or id. A task of another organization reads as not found.",
		InputSchema: schema[taskInput](nil, nil),
	}, bounded(m, m.getTask))

	mcp.AddTool(s, &mcp.Tool{
		Name:        "list_labels",
		Title:       "List labels",
		Annotations: read,
		Description: "Lists the organization's task labels with their ids, for create_task and update_task. Takes nothing. Labels are made in the app, not here.",
	}, bounded(m, m.listLabels))

	mcp.AddTool(s, &mcp.Tool{
		Name:        "list_assignable_people",
		Title:       "List people I can assign",
		Annotations: read,
		Description: "Lists the people the key owner may assign tasks to, with their ids: themselves, and the people on teams they manage (everybody, for an administrator). Takes nothing.",
	}, bounded(m, m.listPeople))

	mcp.AddTool(s, &mcp.Tool{
		Name:        "create_task",
		Title:       "Create a task",
		Annotations: write,
		Description: "Creates a task as the key owner and answers it with its key. Needs a read-write key. Only the title is required; status starts at todo, priority at medium and type at task unless given. An assignee must be the owner or somebody on a team they manage. A blocked task may say what it is blocked on. Dates are YYYY-MM-DD. The task's history marks it as made via this API key.",
		InputSchema: schema[createInput](map[string][]any{"status": statuses, "priority": priorities, "type": taskTypes}, nil),
	}, bounded(m, m.createTask))

	mcp.AddTool(s, &mcp.Tool{
		Name:        "update_task",
		Title:       "Update a task",
		Annotations: write,
		Description: "Changes a task: only the fields given change. Title, description, status, priority, type, assignee, due and start dates, what it is blocked on, its labels, and moving it into a project. Needs a read-write key, and the same rights the owner has in the app: changing who does it follows the org chart. An empty string clears the description, assignee or a date. Answers the task as it is after the change; each change is in its history, via this API key. Tasks cannot be deleted with a key.",
		InputSchema: schema[updateInput](map[string][]any{"status": statuses, "priority": priorities, "type": taskTypes}, nil),
	}, bounded(m, m.updateTask))

	mcp.AddTool(s, &mcp.Tool{
		Name:        "comment_on_task",
		Title:       "Comment on a task",
		Annotations: write,
		Description: "Adds a comment to a task as the key owner. Needs a read-write key. Text only, in Markdown; files cannot be attached with a key. Everybody on the task is told, and anybody @-mentioned. The comment shows it was written via this API key.",
		InputSchema: schema[commentInput](nil, nil),
	}, bounded(m, m.comment))

	mcp.AddTool(s, &mcp.Tool{
		Name:        "link_branch_or_pr",
		Title:       "Link a branch or pull request",
		Annotations: &mcp.ToolAnnotations{DestructiveHint: ptr(false), OpenWorldHint: ptr(true)},
		Description: "Links code to a task. TeamUp links a branch, pull request or commit to a task by itself when its name, title or message contains the task's key (such as PHO-12) and GitHub or Bitbucket reports it, so the usual way is to name your branch as this tool says and put the key in the pull request title. Without repositoryId it only reads: the branch name to use, the repositories of the task's project, and the branches, pull requests and commits already linked. With repositoryId it also creates the branch on that repository (needs a read-write key and write access to the repository through the project). An arbitrary URL cannot be linked.",
		InputSchema: schema[linkInput](nil, nil),
	}, bounded(m, m.link))
}

func ptr[T any](v T) *T { return &v }

type limits map[string][2]float64

// schema is the input schema of T, with each property's allowed values and
// numeric bounds added, and no other properties allowed.
func schema[T any](enums map[string][]any, bounds limits) *jsonschema.Schema {
	sc, err := jsonschema.For[T](nil)
	if err != nil {
		panic(fmt.Sprintf("apikeys: schema of %T: %v", *new(T), err))
	}
	for name, values := range enums {
		sc.Properties[name].Enum = values
	}
	for name, b := range bounds {
		lo, hi := b[0], b[1]
		sc.Properties[name].Minimum = &lo
		sc.Properties[name].Maximum = &hi
	}
	return sc
}

// ── views ─────────────────────────────────────────────────────────────────

// apiTask is a task as the REST API answers it, the part the tools show.
type apiTask struct {
	ID           string     `json:"id"`
	Key          string     `json:"key"`
	Title        string     `json:"title"`
	Description  string     `json:"description"`
	Status       string     `json:"status"`
	Priority     string     `json:"priority"`
	TaskType     string     `json:"taskType"`
	ProjectID    string     `json:"projectId"`
	ProjectName  string     `json:"projectName"`
	AssigneeID   string     `json:"assigneeId"`
	AssigneeName string     `json:"assigneeName"`
	ReporterName string     `json:"reporterName"`
	DueDate      *time.Time `json:"dueDate"`
	StartDate    *time.Time `json:"startDate"`
	BlockedOn    any        `json:"blockedOn"`
	Labels       []struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	} `json:"labels"`
	CreatedAt time.Time `json:"createdAt"`
	UpdatedAt time.Time `json:"updatedAt"`
}

type taskSummary struct {
	ID       string   `json:"id"`
	Key      string   `json:"key"`
	Title    string   `json:"title"`
	Status   string   `json:"status"`
	Priority string   `json:"priority"`
	Type     string   `json:"type"`
	Assignee string   `json:"assignee,omitempty"`
	Project  string   `json:"project,omitempty"`
	DueDate  string   `json:"dueDate,omitempty"`
	Labels   []string `json:"labels,omitempty"`
}

func (t apiTask) summary() taskSummary {
	s := taskSummary{ID: t.ID, Key: t.Key, Title: t.Title, Status: t.Status, Priority: t.Priority, Type: t.TaskType,
		Assignee: t.AssigneeName, Project: t.ProjectName, DueDate: dateOnly(t.DueDate)}
	for _, l := range t.Labels {
		s.Labels = append(s.Labels, l.Name)
	}
	return s
}

type taskDetail struct {
	taskSummary
	URL         string    `json:"url"`
	Description string    `json:"description,omitempty"`
	AssigneeID  string    `json:"assigneeId,omitempty"`
	ProjectID   string    `json:"projectId,omitempty"`
	Reporter    string    `json:"reporter,omitempty"`
	StartDate   string    `json:"startDate,omitempty"`
	BlockedOn   any       `json:"blockedOn,omitempty"`
	CreatedAt   time.Time `json:"createdAt"`
	UpdatedAt   time.Time `json:"updatedAt"`
}

func (m *MCP) detail(t apiTask) taskDetail {
	d := taskDetail{taskSummary: t.summary(), Description: t.Description, AssigneeID: t.AssigneeID, ProjectID: t.ProjectID,
		Reporter: t.ReporterName, StartDate: dateOnly(t.StartDate), BlockedOn: t.BlockedOn, CreatedAt: t.CreatedAt, UpdatedAt: t.UpdatedAt}
	if m.origin != "" {
		d.URL = m.origin + "/tasks/" + t.ID
	}
	return d
}

// ── handlers ──────────────────────────────────────────────────────────────

func (m *MCP) whoami(_ context.Context, req *mcp.CallToolRequest, _ noInput) (*mcp.CallToolResult, any, error) {
	c, err := callerOf(req)
	if err != nil {
		return nil, nil, err
	}
	access := "read and write"
	if c.key.ReadOnly {
		access = "read only"
	}
	expires := "never"
	if c.key.ExpiresAt != nil {
		expires = c.key.ExpiresAt.UTC().Format(time.RFC3339)
	}
	return textResult(map[string]any{
		"user":         map[string]string{"id": c.userID, "name": c.key.OwnerName, "email": c.email},
		"organization": c.orgID,
		"key":          map[string]string{"id": c.key.ID.String(), "name": c.key.Name, "access": access, "expires": expires},
	})
}

func (m *MCP) listProjects(ctx context.Context, req *mcp.CallToolRequest, _ noInput) (*mcp.CallToolResult, any, error) {
	c, err := callerOf(req)
	if err != nil {
		return nil, nil, err
	}
	var out struct {
		Projects []map[string]any `json:"projects"`
	}
	if err := m.call(ctx, c, http.MethodGet, "/projects", nil, nil, &out); err != nil {
		return nil, nil, err
	}
	return textResult(out)
}

func (m *MCP) listTasks(ctx context.Context, c *caller, q url.Values, limit, def int) (*mcp.CallToolResult, any, error) {
	if limit <= 0 {
		limit = def
	}
	var out struct {
		Tasks []apiTask `json:"tasks"`
	}
	if err := m.call(ctx, c, http.MethodGet, "/tasks", q, nil, &out); err != nil {
		return nil, nil, err
	}
	total := len(out.Tasks)
	list := []taskSummary{}
	for i, t := range out.Tasks {
		if i == limit {
			break
		}
		list = append(list, t.summary())
	}
	return textResult(map[string]any{"tasks": list, "shown": len(list), "matching": total})
}

func (m *MCP) listMine(ctx context.Context, req *mcp.CallToolRequest, in listMineInput) (*mcp.CallToolResult, any, error) {
	c, err := callerOf(req)
	if err != nil {
		return nil, nil, err
	}
	q := url.Values{"scope": {"mine"}}
	if in.As != "" {
		q.Set("as", in.As)
	}
	if in.Status != "" {
		q.Set("status", in.Status)
	}
	return m.listTasks(ctx, c, q, in.Limit, 50)
}

func (m *MCP) search(ctx context.Context, req *mcp.CallToolRequest, in searchInput) (*mcp.CallToolResult, any, error) {
	c, err := callerOf(req)
	if err != nil {
		return nil, nil, err
	}
	q := url.Values{}
	for name, value := range map[string]string{"search": strings.TrimSpace(in.Query), "status": in.Status,
		"projectId": in.ProjectID, "assigneeId": in.AssigneeID, "labelId": in.LabelID} {
		if value != "" {
			q.Set(name, value)
		}
	}
	return m.listTasks(ctx, c, q, in.Limit, 25)
}

// task reads a task by its key or id.
func (m *MCP) task(ctx context.Context, c *caller, ref string) (apiTask, error) {
	var t apiTask
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return t, &apiError{Status: http.StatusBadRequest, Message: "Name the task by its key, such as PHO-12, or its id."}
	}
	err := m.call(ctx, c, http.MethodGet, "/tasks/"+url.PathEscape(ref), nil, nil, &t)
	return t, err
}

func (m *MCP) getTask(ctx context.Context, req *mcp.CallToolRequest, in taskInput) (*mcp.CallToolResult, any, error) {
	c, err := callerOf(req)
	if err != nil {
		return nil, nil, err
	}
	t, err := m.task(ctx, c, in.Task)
	if err != nil {
		return nil, nil, err
	}
	var comments struct {
		Comments []struct {
			UserName  string    `json:"userName"`
			Content   string    `json:"content"`
			ViaAPIKey string    `json:"viaApiKey,omitempty"`
			CreatedAt time.Time `json:"createdAt"`
		} `json:"comments"`
	}
	if err := m.call(ctx, c, http.MethodGet, "/tasks/"+t.ID+"/comments", nil, nil, &comments); err != nil {
		return nil, nil, err
	}
	var history struct {
		Activities []map[string]any `json:"activities"`
	}
	if err := m.call(ctx, c, http.MethodGet, "/tasks/"+t.ID+"/activities", nil, nil, &history); err != nil {
		return nil, nil, err
	}
	if len(history.Activities) > 20 {
		history.Activities = history.Activities[:20]
	}
	var code map[string]any
	if err := m.call(ctx, c, http.MethodGet, "/tasks/"+t.ID+"/code", nil, nil, &code); err != nil {
		return nil, nil, err
	}
	return textResult(map[string]any{
		"task": m.detail(t), "comments": comments.Comments, "history": history.Activities, "code": code,
	})
}

func (m *MCP) listLabels(ctx context.Context, req *mcp.CallToolRequest, _ noInput) (*mcp.CallToolResult, any, error) {
	c, err := callerOf(req)
	if err != nil {
		return nil, nil, err
	}
	var out struct {
		Labels []struct {
			ID    string `json:"id"`
			Name  string `json:"name"`
			Color string `json:"color"`
		} `json:"labels"`
	}
	if err := m.call(ctx, c, http.MethodGet, "/labels", nil, nil, &out); err != nil {
		return nil, nil, err
	}
	return textResult(out)
}

func (m *MCP) listPeople(ctx context.Context, req *mcp.CallToolRequest, _ noInput) (*mcp.CallToolResult, any, error) {
	c, err := callerOf(req)
	if err != nil {
		return nil, nil, err
	}
	var out struct {
		Users []map[string]any `json:"users"`
	}
	if err := m.call(ctx, c, http.MethodGet, "/tasks/assignable-users", nil, nil, &out); err != nil {
		return nil, nil, err
	}
	return textResult(map[string]any{"people": out.Users})
}

func blockedBody(b *blockedOnInput) map[string]any {
	if b == nil {
		return nil
	}
	out := map[string]any{"note": b.Note}
	if b.UserID != "" {
		out["userId"] = b.UserID
	}
	if b.TaskID != "" {
		out["taskId"] = b.TaskID
	}
	return out
}

func (m *MCP) createTask(ctx context.Context, req *mcp.CallToolRequest, in createInput) (*mcp.CallToolResult, any, error) {
	c, err := callerOf(req)
	if err != nil {
		return nil, nil, err
	}
	body := map[string]any{"title": in.Title, "description": in.Description}
	for name, value := range map[string]string{"projectId": in.ProjectID, "assigneeId": in.AssigneeID, "status": in.Status,
		"priority": in.Priority, "taskType": in.Type, "dueDate": in.DueDate, "startDate": in.StartDate} {
		if value != "" {
			body[name] = value
		}
	}
	if len(in.LabelIDs) > 0 {
		body["labels"] = in.LabelIDs
	}
	if in.BlockedOn != nil {
		body["blockedOn"] = blockedBody(in.BlockedOn)
	}
	var t apiTask
	if err := m.call(ctx, c, http.MethodPost, "/tasks", nil, body, &t); err != nil {
		return nil, nil, err
	}
	return textResult(map[string]any{"created": m.detail(t)})
}

func (m *MCP) updateTask(ctx context.Context, req *mcp.CallToolRequest, in updateInput) (*mcp.CallToolResult, any, error) {
	c, err := callerOf(req)
	if err != nil {
		return nil, nil, err
	}
	t, err := m.task(ctx, c, in.Task)
	if err != nil {
		return nil, nil, err
	}
	changes := map[string]any{}
	for name, value := range map[string]string{"title": in.Title, "status": in.Status, "priority": in.Priority, "taskType": in.Type} {
		if value != "" {
			changes[name] = value
		}
	}
	if in.Description != nil {
		changes["description"] = *in.Description
	}
	if in.AssigneeID != nil {
		if *in.AssigneeID == "" {
			changes["assigneeId"] = nil
		} else {
			changes["assigneeId"] = *in.AssigneeID
		}
	}
	for name, value := range map[string]*string{"dueDate": in.DueDate, "startDate": in.StartDate} {
		if value != nil {
			changes[name] = *value
		}
	}
	if in.BlockedOn != nil {
		changes["blockedOn"] = blockedBody(in.BlockedOn)
	}
	nothing := len(changes) == 0 && in.ProjectID == "" && len(in.AddLabels) == 0 && len(in.RemoveLabel) == 0
	if nothing {
		return nil, nil, &apiError{Status: http.StatusBadRequest, Message: "Say what to change: at least one field besides task."}
	}
	// The labels are checked before anything changes, so a label that does
	// not exist leaves the task as it was rather than half changed.
	labelNames := map[string]string{}
	if len(in.AddLabels) > 0 || len(in.RemoveLabel) > 0 {
		var known struct {
			Labels []struct {
				ID   string `json:"id"`
				Name string `json:"name"`
			} `json:"labels"`
		}
		if err := m.call(ctx, c, http.MethodGet, "/labels", nil, nil, &known); err != nil {
			return nil, nil, err
		}
		for _, l := range known.Labels {
			labelNames[l.ID] = l.Name
		}
		for _, id := range append(append([]string{}, in.AddLabels...), in.RemoveLabel...) {
			if _, ok := labelNames[id]; !ok {
				return nil, nil, &apiError{Status: http.StatusBadRequest,
					Message: "There is no label " + strconv.Quote(id) + " in this organization; list_labels gives their ids. Nothing was changed."}
			}
		}
	}

	// The fields change in one request; moving it and its labels are one
	// request each, in this order. Should one be refused (the rate limit, a
	// permission), the answer says exactly which were already applied.
	type step struct {
		what         string
		method, path string
		body         any
	}
	var steps []step
	if len(changes) > 0 {
		var names []string
		for name := range changes {
			names = append(names, fieldName(name))
		}
		sort.Strings(names)
		steps = append(steps, step{strings.Join(names, ", "), http.MethodPatch, "/tasks/" + t.ID, changes})
	}
	if in.ProjectID != "" {
		steps = append(steps, step{"move to project " + in.ProjectID, http.MethodPost, "/tasks/" + t.ID + "/project", map[string]string{"projectId": in.ProjectID}})
	}
	for _, id := range in.AddLabels {
		steps = append(steps, step{"add label " + labelNames[id], http.MethodPost, "/tasks/" + t.ID + "/labels", map[string]string{"labelId": id}})
	}
	for _, id := range in.RemoveLabel {
		steps = append(steps, step{"remove label " + labelNames[id], http.MethodDelete, "/tasks/" + t.ID + "/labels/" + id, nil})
	}
	for i, st := range steps {
		if err := m.call(ctx, c, st.method, st.path, nil, st.body, nil); err != nil {
			var api *apiError
			if !errors.As(err, &api) {
				api = &apiError{Status: http.StatusInternalServerError, Message: err.Error()}
			}
			var done, left []string
			for _, d := range steps[:i] {
				done = append(done, d.what)
			}
			for _, l := range steps[i:] {
				left = append(left, l.what)
			}
			msg := api.Message
			if len(done) == 0 {
				msg += ". Nothing was changed."
			} else {
				msg += ". Already applied: " + strings.Join(done, "; ") + "."
			}
			msg += " Not applied: " + strings.Join(left, "; ") + "."
			return nil, nil, &apiError{Status: api.Status, Message: msg}
		}
	}
	after, err := m.task(ctx, c, t.ID)
	if err != nil {
		return nil, nil, err
	}
	return textResult(map[string]any{"updated": m.detail(after)})
}

// fieldName is a task field as an agent reads it in an answer.
func fieldName(name string) string {
	switch name {
	case "assigneeId":
		return "assignee"
	case "dueDate":
		return "due date"
	case "startDate":
		return "start date"
	case "taskType":
		return "type"
	case "blockedOn":
		return "blocked on"
	}
	return name
}

func (m *MCP) comment(ctx context.Context, req *mcp.CallToolRequest, in commentInput) (*mcp.CallToolResult, any, error) {
	c, err := callerOf(req)
	if err != nil {
		return nil, nil, err
	}
	if strings.TrimSpace(in.Text) == "" {
		return nil, nil, &apiError{Status: http.StatusBadRequest, Message: "Write the comment's text."}
	}
	t, err := m.task(ctx, c, in.Task)
	if err != nil {
		return nil, nil, err
	}
	var out map[string]any
	if err := m.call(ctx, c, http.MethodPost, "/tasks/"+t.ID+"/comments", nil, map[string]any{"content": in.Text}, &out); err != nil {
		return nil, nil, err
	}
	return textResult(map[string]any{"commented": out, "task": t.Key})
}

func (m *MCP) link(ctx context.Context, req *mcp.CallToolRequest, in linkInput) (*mcp.CallToolResult, any, error) {
	c, err := callerOf(req)
	if err != nil {
		return nil, nil, err
	}
	t, err := m.task(ctx, c, in.Task)
	if err != nil {
		return nil, nil, err
	}
	out := map[string]any{
		"task":       t.Key,
		"branchName": integrations.BranchName(t.Key, t.Title),
		"howLinking": fmt.Sprintf("Anything whose branch name, pull request title or commit message contains %s is linked to this task when GitHub or Bitbucket reports it.", t.Key),
	}
	if in.RepositoryID != "" {
		var branch map[string]any
		body := map[string]string{"repositoryId": in.RepositoryID}
		if in.Base != "" {
			body["base"] = in.Base
		}
		if err := m.call(ctx, c, http.MethodPost, "/tasks/"+t.ID+"/branches", nil, body, &branch); err != nil {
			return nil, nil, err
		}
		out["started"] = branch
	}
	var projects struct {
		Projects []struct {
			ID           string           `json:"id"`
			Repositories []map[string]any `json:"repositories"`
		} `json:"projects"`
	}
	if t.ProjectID != "" {
		if err := m.call(ctx, c, http.MethodGet, "/projects", nil, nil, &projects); err != nil {
			return nil, nil, err
		}
		for _, p := range projects.Projects {
			if p.ID == t.ProjectID {
				out["repositories"] = p.Repositories
			}
		}
	} else {
		out["repositories"] = []any{}
		out["note"] = "This task is in no project, so no repository is linked to it; move it into a project to start a branch from TeamUp."
	}
	var code map[string]any
	if err := m.call(ctx, c, http.MethodGet, "/tasks/"+t.ID+"/code", nil, nil, &code); err != nil {
		return nil, nil, err
	}
	out["linked"] = code
	return textResult(out)
}
