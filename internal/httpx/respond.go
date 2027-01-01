// Package httpx holds the small HTTP conventions shared by every feature
// package, so a service error turns into the same response shape everywhere.
package httpx

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"reflect"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/go-playground/validator/v10"
	"github.com/jackc/pgx/v5/pgconn"

	apperrors "github.com/teamup/teamup/pkg/errors"
)

// StatusClientClosedRequest is what a request the caller cancelled is
// answered and counted as: nginx's 499, a client error.
const StatusClientClosedRequest = 499

// Error writes err with the status its code implies. Client errors carry their
// own message, and the sentence per field when they have one; server errors are
// replaced by fallback so internal detail - constraint names, driver text -
// never reaches the caller.
func Error(c *gin.Context, err error, fallback string) {
	err = appendOnly(err)
	// The caller went away (a search box cancelling words since replaced), and
	// the work stopped with its context: not a server failure, so not a 500 in
	// the error rate. Nobody reads the answer.
	if errors.Is(err, context.Canceled) && c.Request.Context().Err() != nil {
		c.AbortWithStatus(StatusClientClosedRequest)
		return
	}
	status := apperrors.HTTPStatus(err)
	body := gin.H{"error": apperrors.PublicMessage(err, fallback)}
	if fields := apperrors.GetFields(err); len(fields) > 0 && status < http.StatusInternalServerError {
		body["fields"] = fields
	}
	// A quota refusal says whose limit refused it and by how much, so the
	// page can show the numbers beside the words.
	if apperrors.GetCode(err) == apperrors.CodeQuotaExceeded {
		body["code"] = apperrors.CodeQuotaExceeded
		details := apperrors.GetDetails(err)
		for _, k := range []string{"usedBytes", "quotaBytes", "scope"} {
			if v, ok := details[k]; ok {
				body[k] = v
			}
		}
	}
	// A file refused for not being what its name says is named, so the page
	// can put the words on that file rather than on the whole upload.
	if apperrors.GetCode(err) == apperrors.CodeFileMismatch {
		body["code"] = apperrors.CodeFileMismatch
		if v, ok := apperrors.GetDetails(err)["filename"]; ok {
			body["filename"] = v
		}
	}
	// A virus found, or a scanner that does not answer, is said in place
	// too, on the file it names when it names one.
	if code := apperrors.GetCode(err); code == apperrors.CodeInfected || code == apperrors.CodeScannerUnavailable {
		body["code"] = code
		for _, k := range []string{"filename", "signature"} {
			if v, ok := apperrors.GetDetails(err)[k]; ok {
				body[k] = v
			}
		}
	}
	c.JSON(status, body)
}

// SentenceAppendOnly answers a change the database refused because it would
// change or delete the record of somebody reading another person's mail
// (migration 0093): deleting an organization or a person that has such rows.
const SentenceAppendOnly = "This holds a permanent record of reading somebody's mail, which cannot be changed or deleted. Ask the server's operator."

// appendOnly turns the database's refusal to change or delete a mail access
// audit row into a conflict with a sentence, rather than a server error.
func appendOnly(err error) error {
	var pg *pgconn.PgError
	if errors.As(err, &pg) && strings.Contains(pg.Message, "mail access audit rows cannot be changed or deleted") {
		return apperrors.New(apperrors.CodeConflict, SentenceAppendOnly)
	}
	return err
}

// Bind reads the request's JSON body into req, and answers 400 itself when it
// cannot, returning false. A field that fails its binding tags is named by its
// JSON name with a plain sentence; a body that is not JSON is one sentence.
func Bind(c *gin.Context, req any) bool {
	err := c.ShouldBindJSON(req)
	if err == nil {
		return true
	}
	var verrs validator.ValidationErrors
	if errors.As(err, &verrs) {
		fields := make(map[string]string, len(verrs))
		for _, fe := range verrs {
			name := jsonName(req, fe.StructField())
			if _, seen := fields[name]; !seen {
				fields[name] = fieldSentence(fe)
			}
		}
		Error(c, apperrors.Fields(apperrors.CodeValidation, fields), "That request could not be read.")
		return false
	}
	var typeErr *json.UnmarshalTypeError
	if errors.As(err, &typeErr) && typeErr.Field != "" {
		name := typeErr.Field
		if i := strings.LastIndex(name, "."); i >= 0 {
			name = name[i+1:]
		}
		Error(c, apperrors.Field(apperrors.CodeValidation, name, "That is not the kind of value this field takes."), "")
		return false
	}
	Error(c, apperrors.New(apperrors.CodeValidation, "That request could not be read."), "")
	return false
}

// jsonName is the JSON name of the struct field of req called structField, or
// the Go name with a lower-case first letter when it cannot be found.
func jsonName(req any, structField string) string {
	t := reflect.TypeOf(req)
	for t != nil && t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	if t != nil && t.Kind() == reflect.Struct {
		if f, ok := t.FieldByName(structField); ok {
			if tag := strings.Split(f.Tag.Get("json"), ",")[0]; tag != "" && tag != "-" {
				return tag
			}
		}
	}
	if structField == "" {
		return structField
	}
	return strings.ToLower(structField[:1]) + structField[1:]
}

// fieldSentence turns one failed binding rule into a sentence for a person.
func fieldSentence(fe validator.FieldError) string {
	switch fe.Tag() {
	case "required":
		return requiredSentence(fe.StructField())
	case "max":
		if fe.Kind() == reflect.String {
			return fmt.Sprintf("At most %s characters.", fe.Param())
		}
		return fmt.Sprintf("At most %s.", fe.Param())
	case "min":
		if fe.Kind() == reflect.String {
			return fmt.Sprintf("At least %s characters.", fe.Param())
		}
		return fmt.Sprintf("At least %s.", fe.Param())
	case "oneof":
		return "Choose one of: " + strings.Join(strings.Fields(fe.Param()), ", ") + "."
	case "email":
		return "Enter an email address."
	case "uuid", "uuid4":
		return "That is not a valid choice."
	}
	return "That value is not right."
}

// requiredSentence is what a missing field says. Only a field that is a name
// is asked for as one; the rest get a sentence that is true for any of them.
func requiredSentence(structField string) string {
	switch strings.ToLower(structField) {
	case "name", "title", "orgname":
		return "Give it a name."
	case "content", "body", "text", "message":
		return "Write something."
	case "email":
		return "Enter an email address."
	case "password", "newpassword":
		return "Enter a password."
	}
	return "This is required."
}
