package handler

import (
	"net/http"

	"github.com/alexandrmotologa/bubble-ai-kit/internal/app"
)

// Execute handles POST /api/execute on Vercel Go Serverless Runtime.
func Execute(w http.ResponseWriter, r *http.Request) {
	app.DefaultServer().HandleExecute(w, r)
}
