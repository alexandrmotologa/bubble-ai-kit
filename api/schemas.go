package handler

import (
	"net/http"

	"github.com/alexandrmotologa/bubble-ai-kit/internal/app"
)

// Schemas handles GET/POST /api/schemas on Vercel Go Serverless Runtime.
func Schemas(w http.ResponseWriter, r *http.Request) {
	app.DefaultServer().HandleSchemas(w, r)
}
