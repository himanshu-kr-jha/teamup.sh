package httpx

// Acceptance tests for product-gaps-dec section 2 (one error shape, field
// errors from the server). Written before the build, from the spec alone.

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	apperrors "github.com/teamup/teamup/pkg/errors"
)

type errorBody struct {
	Error  string            `json:"error"`
	Fields map[string]string `json:"fields"`
}

// writeError runs Error on a bare gin context and returns what the client gets.
func writeError(t *testing.T, err error, fallback string) (int, errorBody, map[string]any) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodGet, "/", nil)
	Error(c, err, fallback)
	var body errorBody
	if e := json.Unmarshal(w.Body.Bytes(), &body); e != nil {
		t.Fatalf("decode %q: %v", w.Body.String(), e)
	}
	raw := map[string]any{}
	_ = json.Unmarshal(w.Body.Bytes(), &raw)
	return w.Code, body, raw
}

// Section 2, criterion 1: one field.
func TestAFieldErrorCarriesItsFields(t *testing.T) {
	msg := "There is already a channel called “design”."
	code, body, _ := writeError(t, apperrors.Field(apperrors.CodeConflict, "name", msg), "failed")
	if code != http.StatusConflict {
		t.Errorf("status: got %d, want 409", code)
	}
	if body.Error != msg {
		t.Errorf("error: got %q, want %q", body.Error, msg)
	}
	if len(body.Fields) != 1 || body.Fields["name"] != msg {
		t.Errorf("fields: got %v, want {name: %q}", body.Fields, msg)
	}

	// The same with a validation code is a 400.
	code, body, _ = writeError(t, apperrors.Field(apperrors.CodeValidation, "title", "Give it a name."), "failed")
	if code != http.StatusBadRequest || body.Fields["title"] != "Give it a name." || body.Error != "Give it a name." {
		t.Errorf("validation field error: %d %+v", code, body)
	}
}

// Section 2, criterion 1: two fields are summarised in error.
func TestSeveralFieldErrorsAreSummarised(t *testing.T) {
	err := apperrors.Fields(apperrors.CodeValidation, map[string]string{
		"title":   "Give it a name.",
		"dueDate": "Choose a date on or after the start date.",
	})
	code, body, _ := writeError(t, err, "failed")
	if code != http.StatusBadRequest {
		t.Errorf("status: got %d, want 400", code)
	}
	if body.Error != "Some fields need attention." {
		t.Errorf("error: got %q, want the summary", body.Error)
	}
	if body.Fields["title"] != "Give it a name." || body.Fields["dueDate"] != "Choose a date on or after the start date." || len(body.Fields) != 2 {
		t.Errorf("fields: got %v", body.Fields)
	}
}

// Section 2, criterion 1: a 5xx never carries fields, and says the fallback.
func TestAServerErrorNeverCarriesFields(t *testing.T) {
	err := apperrors.Field(apperrors.CodeInternal, "name", "pq: duplicate key value violates unique constraint")
	code, body, raw := writeError(t, err, "Could not create channel.")
	if code != http.StatusInternalServerError {
		t.Errorf("status: got %d, want 500", code)
	}
	if _, has := raw["fields"]; has {
		t.Errorf("a 5xx carried fields: %v", raw)
	}
	if body.Error != "Could not create channel." {
		t.Errorf("error: got %q, want the fallback", body.Error)
	}
	// Precondition that the field constructor exists and keeps its field at all,
	// so this test is not passing only because nothing carries fields yet.
	_, ok, _ := writeError(t, apperrors.Field(apperrors.CodeValidation, "name", "Give it a name."), "x")
	if ok.Fields["name"] == "" {
		t.Error("precondition: a 4xx field error should carry its field")
	}
}

// bindRouter answers POST / by binding into a struct with the usual tags.
func bindRouter() *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.POST("/", func(c *gin.Context) {
		var req struct {
			Title    string `json:"title" binding:"required,max=10"`
			Priority string `json:"priority" binding:"omitempty,oneof=low medium high urgent"`
		}
		if !Bind(c, &req) {
			return
		}
		c.JSON(http.StatusOK, gin.H{"ok": true})
	})
	return r
}

func postRaw(r *gin.Engine, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

// goText is what a raw validator error looks like; none of it may reach a person.
var goText = []string{"Key:", "Error:Field", "validation for", "tag", "struct", "Title", "Priority", "required", "oneof"}

// Section 2, criterion 2.
func TestABindingErrorNamesTheJSONField(t *testing.T) {
	r := bindRouter()
	cases := []struct {
		name, body, field string
	}{
		{"missing", `{}`, "title"},
		{"over the max", `{"title":"` + strings.Repeat("x", 11) + `"}`, "title"},
		{"outside the oneof", `{"title":"ok","priority":"whenever"}`, "priority"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w := postRaw(r, tc.body)
			if w.Code != http.StatusBadRequest {
				t.Fatalf("status: got %d, want 400: %s", w.Code, w.Body.String())
			}
			var body errorBody
			if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
				t.Fatalf("decode: %v", err)
			}
			if body.Fields[tc.field] == "" {
				t.Errorf("fields should name %q by its JSON name: %v", tc.field, body.Fields)
			}
			for _, bad := range goText {
				if strings.Contains(w.Body.String(), bad) {
					t.Errorf("the answer holds Go text %q: %s", bad, w.Body.String())
				}
			}
		})
	}

	// The plain sentences the spec names.
	w := postRaw(r, `{}`)
	var body errorBody
	_ = json.Unmarshal(w.Body.Bytes(), &body)
	if body.Fields["title"] != "Give it a name." {
		t.Errorf("a missing title: got %q, want %q", body.Fields["title"], "Give it a name.")
	}
	w = postRaw(r, `{"title":"`+strings.Repeat("x", 11)+`"}`)
	body = errorBody{}
	_ = json.Unmarshal(w.Body.Bytes(), &body)
	if body.Fields["title"] != "At most 10 characters." {
		t.Errorf("a long title: got %q, want %q", body.Fields["title"], "At most 10 characters.")
	}
	w = postRaw(r, `{"title":"ok","priority":"whenever"}`)
	body = errorBody{}
	_ = json.Unmarshal(w.Body.Bytes(), &body)
	if body.Fields["priority"] != "Choose one of: low, medium, high, urgent." {
		t.Errorf("a priority outside the list: got %q", body.Fields["priority"])
	}

	// And a good body still goes through.
	if w := postRaw(r, `{"title":"ok","priority":"high"}`); w.Code != http.StatusOK {
		t.Errorf("a good body: got %d %s", w.Code, w.Body.String())
	}
}

// Section 2, criterion 2.
func TestMalformedJSONIsOneSentence(t *testing.T) {
	w := postRaw(bindRouter(), `{"title": `)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("status: got %d, want 400", w.Code)
	}
	raw := map[string]any{}
	if err := json.Unmarshal(w.Body.Bytes(), &raw); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if raw["error"] != "That request could not be read." {
		t.Errorf("error: got %v", raw["error"])
	}
	if _, has := raw["fields"]; has {
		t.Errorf("malformed JSON has no fields: %v", raw)
	}
}

// A missing field says something true for that field, not "Give it a name."
// for every one of them.
func TestARequiredFieldSaysSomethingRightForTheField(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.POST("/", func(c *gin.Context) {
		var req struct {
			Name     string `json:"name" binding:"required"`
			Title    string `json:"title" binding:"required"`
			Content  string `json:"content" binding:"required"`
			Email    string `json:"email" binding:"required,email"`
			Password string `json:"password" binding:"required"`
			Emoji    string `json:"emoji" binding:"required"`
			UserID   string `json:"userId" binding:"required"`
		}
		if !Bind(c, &req) {
			return
		}
		c.JSON(http.StatusOK, gin.H{"ok": true})
	})
	w := postRaw(r, `{}`)
	var body errorBody
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	want := map[string]string{
		"name":     "Give it a name.",
		"title":    "Give it a name.",
		"content":  "Write something.",
		"email":    "Enter an email address.",
		"password": "Enter a password.",
		"emoji":    "This is required.",
		"userId":   "This is required.",
	}
	for field, sentence := range want {
		if body.Fields[field] != sentence {
			t.Errorf("%s: got %q, want %q", field, body.Fields[field], sentence)
		}
	}
}
