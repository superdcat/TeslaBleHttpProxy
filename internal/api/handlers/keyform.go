package handlers

// Key forms (superdcat fork, UC1026). POST /gen_keys and POST /remove_keys read the role of the
// key from the form. FormValue ignores the error of the parsing, so a body cut short fell back
// on the default role (gen_keys) or on the role of the URL (remove_keys): a key was generated or
// removed without the form having been read. Both handlers now parse the form first and change
// nothing when it cannot be read in full.

import (
	"errors"
	"net/http"

	"github.com/wimaha/TeslaBleHttpProxy/internal/api/models"
	"github.com/wimaha/TeslaBleHttpProxy/internal/logging"
)

const (
	// keyFormMaxMemory is the memory the multipart parsing may use before it spills to disk; the
	// body is already bounded by readRequestBody (MaxRequestBody).
	keyFormMaxMemory = 32 << 20

	genKeysFormError    = "The form could not be read in full: no key was generated. Please retry."
	removeKeysFormError = "The form could not be read in full: no key was removed. Please retry."
)

// parseKeyForm parses the form of r in full: ParseForm first (ParseMultipartForm loses its
// error when the body is not multipart), then the multipart form if there is one.
func parseKeyForm(r *http.Request) error {
	if err := r.ParseForm(); err != nil {
		return err
	}
	if err := r.ParseMultipartForm(keyFormMaxMemory); err != nil && !errors.Is(err, http.ErrNotMultipart) {
		return err
	}
	return nil
}

// refuseKeyForm answers a key form that could not be read: an error message on the dashboard,
// nothing changed. The error comes from the client, so it is bounded in the log and never
// repeated in the message.
func refuseKeyForm(w http.ResponseWriter, r *http.Request, handler, message string, err error) {
	logging.Error("Cannot read the key form, no key changed", "Handler", handler, "Error", boundRunes(err.Error(), maxLoggedURLRunes))
	models.MainMessageStack.Push(models.Message{
		Title:   "Error",
		Message: message,
		Type:    models.Error,
	})
	http.Redirect(w, r, "/dashboard", http.StatusSeeOther)
}
