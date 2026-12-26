package httpapi

import (
	_ "embed"
	"net/http"
)

// openAPIDoc describes every route of this package (OpenAPI 3.1).
// openapi_test.go compares it with the routes and with real replies.
//
//go:embed openapi.json
var openAPIDoc []byte

func (sv *server) openAPI(w http.ResponseWriter, r *http.Request) {
	h := w.Header()
	h.Set("Content-Type", "application/json")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Cache-Control", "public, max-age=3600")
	// The description is public and the same for everybody.
	h.Set("Access-Control-Allow-Origin", "*")
	w.Write(openAPIDoc)
}
