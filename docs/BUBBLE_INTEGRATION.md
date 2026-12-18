# Bubble.io Integration Guide

`bubble-ai-kit` supports two native integration paths in Bubble.io: the **API Connector** and **Plugin Editor v4 Server-Side Actions (SSA)**.

## Option 1: Bubble API Connector

1. In the web studio, define or select a schema (for example `lead-qualification` or `invoice-extract`), verify a test run, and click **Export Bubble Artifacts**.
2. Copy or download the **API Connector JSON** (`bubble-plugins/api-connector-export.json`).
3. In Bubble's **Plugins -> API Connector**, add a shared API group (`Bubble AI Kit`) and create a `POST` action pointing to `https://<your-deployment>/api/execute`.
4. Set these headers on the call:
   - `Content-Type: application/json`
   - `X-Bubble-App-Id`: Your Bubble app slug (for example `my-saas-app`)
   - `X-Bubble-User-Id`: `Current User's unique id` (dynamic)
   - `X-User-Plan`: `Current User's subscription_tier` (`free`, `pro`, or `enterprise`)
   - `X-Api-Key`: Optional `BUBBLEKIT_API_KEY`
5. Enable **"Include errors in response and allow workflow actions to continue"** so Bubble workflows can inspect `ok` and `errorCode` cleanly instead of halting on HTTP 4xx/422.
6. Click **Initialize call** once against `/api/execute`. Every returned key in `data` matches Bubble's strict field types (`text`, `number`, `yes/no`, `list of texts`).

## Option 2: Plugin Editor v4 Server-Side Action (Node.js)

1. Open your Bubble Plugin in Plugin Editor v4 and add a new **Server-side action** (`Run Safe AI Schema`).
2. Paste the contents of [`bubble-plugins/server-side-action.js`](../bubble-plugins/server-side-action.js) into the `Action code` editor.
3. Define these action **Fields**:
   - `endpoint_url` (text)
   - `api_key` (text, optional)
   - `bubble_app_id` (text)
   - `bubble_user_id` (text)
   - `user_plan` (text: `free`, `pro`, or `enterprise`)
   - `schema_slug` (text)
   - `prompt` (text)
   - `restore_pii` (yes/no, default `yes`)
4. Define these **Returned values**:
   - `ok` (yes/no)
   - `data_json` (text)
   - `repairs_count` (number)
   - `pii_masked_count` (number)
   - `credits_remaining` (number)
   - `error_code` (text)
   - `error_message` (text)
