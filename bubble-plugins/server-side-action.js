async function(properties, context) {
  // Bubble Plugin Editor v4 Server-Side Action (Node.js)
  // Paste into Action code in Bubble Plugin Editor v4.
  const baseUrl = (properties.endpoint_url || "https://your-bubble-ai-kit.vercel.app").replace(/\/+$/, "");
  const controller = new AbortController();
  const timer = setTimeout(() => controller.abort(), 22000);

  try {
    const headers = {
      "Content-Type": "application/json",
      "X-Bubble-App-Id": properties.bubble_app_id || "bubble-app",
      "X-Bubble-User-Id": properties.bubble_user_id || "anonymous",
      "X-User-Plan": properties.user_plan || "free"
    };
    if (properties.api_key) {
      headers["X-Api-Key"] = properties.api_key;
    }

    const response = await fetch(baseUrl + "/api/execute", {
      method: "POST",
      headers,
      signal: controller.signal,
      body: JSON.stringify({
        schemaSlug: properties.schema_slug || "lead-qualification",
        prompt: properties.prompt || "",
        restorePii: properties.restore_pii !== false
      })
    });

    const payload = await response.json();
    return {
      ok: Boolean(payload.ok),
      data_json: payload.data ? JSON.stringify(payload.data) : "{}",
      repairs_count: Array.isArray(payload.repairsApplied) ? payload.repairsApplied.length : 0,
      pii_masked_count: payload.pii ? Number(payload.pii.maskedCount || 0) : 0,
      credits_remaining: payload.usage ? Number(payload.usage.creditsRemaining || 0) : 0,
      error_code: payload.errorCode || "",
      error_message: payload.errorMessage || ""
    };
  } catch (err) {
    return {
      ok: false,
      data_json: "{}",
      repairs_count: 0,
      pii_masked_count: 0,
      credits_remaining: 0,
      error_code: err.name === "AbortError" ? "BUBBLE_BUDGET_ABORT" : "PROXY_NETWORK_ERROR",
      error_message: err.message || "Request failed"
    };
  } finally {
    clearTimeout(timer);
  }
}
