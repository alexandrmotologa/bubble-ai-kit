package handler

import (
	"net/http"

	"github.com/alexandrmotologa/bubble-ai-kit/internal/app"
)

// Health handles GET /api/health on Vercel Go Serverless Runtime.
func Health(w http.ResponseWriter, r *http.Request) {
	app.DefaultServer().HandleHealth(w, r)
}
