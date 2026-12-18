package handler

import (
	"net/http"

	"github.com/alexandrmotologa/bubble-ai-kit/internal/app"
)

// Webhooks handles POST /api/webhooks on Vercel Go Serverless Runtime.
func Webhooks(w http.ResponseWriter, r *http.Request) {
	app.DefaultServer().HandleWebhooks(w, r)
}
