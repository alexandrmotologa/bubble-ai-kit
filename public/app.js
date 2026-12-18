(() => {
  const SESSION_KEY = getOrCreateSessionKey();

  const SAMPLE_PROMPTS = {
    lead: "Hi team, I am Elena Rostova (elena.rostova@acme.io, +40 721 555 123). We need 45 seats on the enterprise tier to eliminate manual invoice triage and slow Bubble workflow approvals.",
    invoice: "Invoice INV-2026-8841 from Nordik Cloud GmbH. Total payable EUR 2,480.00 including VAT. Settlement IBAN DE89 3704 0044 0532 0130 00. Items: Annual API proxy cluster, Dedicated PII audit retention.",
    support: "URGENT production outage: webhook sync down for billing@veloce.app, priority 95. Needs immediate bug escalation for Bubble Plugin v4 timeout."
  };

  const state = {
    schemas: [],
    activeSlug: "lead-qualification",
    draft: null,
    logs: [],
    usage: [],
    apiConnectorJson: "",
    ssaJs: "",
    activeExportTab: "connector",
    lastRunSucceeded: false,
    isDirty: false,
    busy: false
  };

  const els = {
    runtimeBadge: document.getElementById("runtime-badge"),
    schemaTabs: document.getElementById("schema-tabs"),
    dirtyPill: document.getElementById("dirty-pill"),
    schemaStatusPill: document.getElementById("schema-status-pill"),
    schemaName: document.getElementById("schema-name"),
    schemaSlug: document.getElementById("schema-slug"),
    schemaPrompt: document.getElementById("schema-prompt"),
    fieldCount: document.getElementById("field-count"),
    fieldsList: document.getElementById("fields-list"),
    tenantPlan: document.getElementById("tenant-plan"),
    bubbleAppId: document.getElementById("bubble-app-id"),
    bubbleUserId: document.getElementById("bubble-user-id"),
    runtimePrompt: document.getElementById("runtime-prompt"),
    providerMode: document.getElementById("provider-mode"),
    faultMode: document.getElementById("fault-mode"),
    restorePii: document.getElementById("restore-pii"),
    btnRun: document.getElementById("btn-run-pipeline"),
    runSpinner: document.getElementById("run-spinner"),
    runLabel: document.getElementById("run-label"),
    btnSaveSchema: document.getElementById("btn-save-schema"),
    btnNewSchema: document.getElementById("btn-new-schema"),
    btnAddField: document.getElementById("btn-add-field"),
    btnPublishSchema: document.getElementById("btn-publish-schema"),
    btnOpenExport: document.getElementById("btn-open-export"),
    btnCloseExport: document.getElementById("btn-close-export"),
    btnCopyExport: document.getElementById("btn-copy-export"),
    btnDownloadExport: document.getElementById("btn-download-export"),
    exportModal: document.getElementById("export-modal"),
    exportCodeBox: document.getElementById("export-code-box"),
    tabConnector: document.getElementById("tab-connector"),
    tabSsa: document.getElementById("tab-ssa"),
    toastBanner: document.getElementById("toast-banner"),
    stageProviderBadge: document.getElementById("stage-provider-badge"),
    metricPlan: document.getElementById("metric-plan"),
    metricCredits: document.getElementById("metric-credits"),
    metricLatency: document.getElementById("metric-latency"),
    metricCounts: document.getElementById("metric-counts"),
    piiSummaryPill: document.getElementById("pii-summary-pill"),
    piiFindingsBar: document.getElementById("pii-findings-bar"),
    piiMaskedPreview: document.getElementById("pii-masked-preview"),
    repairStatusPill: document.getElementById("repair-status-pill"),
    repairTagsBar: document.getElementById("repair-tags-bar"),
    rawOutputBox: document.getElementById("raw-output-box"),
    repairedOutputBox: document.getElementById("repaired-output-box"),
    webhookUrl: document.getElementById("webhook-url"),
    btnTestWebhook: document.getElementById("btn-test-webhook"),
    webhookStatusPill: document.getElementById("webhook-status-pill"),
    webhookFeedback: document.getElementById("webhook-feedback"),
    logsTbody: document.getElementById("logs-tbody")
  };

  function getOrCreateSessionKey() {
    const keyName = "bubblekit_session_key";
    let existing = window.localStorage.getItem(keyName);
    if (!existing || !/^[a-zA-Z0-9_-]{3,64}$/.test(existing)) {
      existing = "ws-" + Math.random().toString(36).slice(2, 10);
      window.localStorage.setItem(keyName, existing);
    }
    return existing;
  }

  function escapeHtml(str) {
    return String(str)
      .replace(/&/g, "&amp;")
      .replace(/</g, "&lt;")
      .replace(/>/g, "&gt;")
      .replace(/"/g, "&quot;");
  }

  function showToast(msg, variant = "success") {
    els.toastBanner.textContent = msg;
    els.toastBanner.className = "toast-banner " + variant;
    els.toastBanner.hidden = false;
  }

  function hideToast() {
    els.toastBanner.hidden = true;
  }

  async function apiFetch(path, options = {}) {
    const headers = Object.assign(
      {
        "Content-Type": "application/json",
        "X-Workspace-Session": SESSION_KEY
      },
      options.headers || {}
    );
    const resp = await fetch(path, Object.assign({}, options, { headers }));
    const data = await resp.json().catch(() => ({}));
    return { status: resp.status, data };
  }

  async function loadHealth() {
    try {
      const { data } = await apiFetch("/api/health");
      if (data.ok) {
        const storeLabel = data.store === "supabase" ? "Supabase RLS" : "In-Memory Store";
        const sec = Math.round((data.timeoutBudgetMs || 18000) / 1000);
        els.runtimeBadge.textContent = `${storeLabel} · ${sec}s budget`;
      }
    } catch {
      els.runtimeBadge.textContent = "Runtime unreachable";
    }
  }

  async function loadSchemas(preferredSlug) {
    const slugParam = preferredSlug ? `?slug=${encodeURIComponent(preferredSlug)}` : "";
    const { status, data } = await apiFetch(`/api/schemas${slugParam}`);
    if (status >= 400 || !data.ok) {
      showToast(data.errorMessage || "Failed to load Bubble schemas.", "error");
      return;
    }
    state.schemas = Array.isArray(data.schemas) ? data.schemas : [];
    state.logs = Array.isArray(data.logs) ? data.logs : [];
    state.usage = Array.isArray(data.usage) ? data.usage : [];
    state.apiConnectorJson = data.apiConnectorJson || "";
    state.ssaJs = data.ssaJs || "";

    const targetSlug = preferredSlug || state.activeSlug;
    const match = state.schemas.find((s) => s.slug === targetSlug) || state.schemas[0];
    if (match) {
      selectSchema(match);
    }
    renderLogs();
  }

  function setDirty(dirty) {
    state.isDirty = Boolean(dirty);
    if (els.dirtyPill) {
      els.dirtyPill.hidden = !state.isDirty;
    }
  }

  function resetInspector() {
    els.stageProviderBadge.textContent = "Waiting for run";
    els.stageProviderBadge.className = "pill pill-neutral";
    els.metricPlan.textContent = "-";
    els.metricCredits.textContent = "-";
    els.metricLatency.textContent = "-";
    els.metricCounts.textContent = "-";
    els.piiSummaryPill.textContent = "0 masked";
    els.piiSummaryPill.className = "pill pill-neutral";
    els.piiFindingsBar.innerHTML = "";
    els.piiMaskedPreview.textContent = "Run the pipeline to inspect the masked outbound prompt sent to upstream models.";
    els.repairStatusPill.textContent = "Idle";
    els.repairStatusPill.className = "pill pill-neutral";
    els.repairTagsBar.innerHTML = "";
    els.rawOutputBox.textContent = "{}";
    els.repairedOutputBox.className = "code-box code-box-valid mono";
    els.repairedOutputBox.textContent = "{}";
  }

  function selectSchema(schema, isNew = false) {
    state.activeSlug = schema.slug;
    state.draft = JSON.parse(JSON.stringify(schema));
    state.lastRunSucceeded = false;
    els.btnPublishSchema.disabled = true;
    setDirty(isNew);
    resetInspector();

    renderSchemaTabs();
    renderDraftForm();
    if (schema.slug.includes("invoice")) {
      els.runtimePrompt.value = SAMPLE_PROMPTS.invoice;
    } else if (schema.slug.includes("support")) {
      els.runtimePrompt.value = SAMPLE_PROMPTS.support;
    } else {
      els.runtimePrompt.value = SAMPLE_PROMPTS.lead;
    }
  }

  function renderSchemaTabs() {
    els.schemaTabs.innerHTML = "";
    state.schemas.forEach((s) => {
      const btn = document.createElement("button");
      btn.type = "button";
      btn.className = "schema-tab" + (s.slug === state.activeSlug ? " active" : "");
      btn.textContent = s.name;
      btn.addEventListener("click", async () => {
        await loadSchemas(s.slug);
      });
      els.schemaTabs.appendChild(btn);
    });
  }

  function renderDraftForm() {
    const d = state.draft;
    if (!d) return;
    els.schemaName.value = d.name || "";
    els.schemaSlug.value = d.slug || "";
    els.schemaPrompt.value = d.systemPrompt || "";
    const statusText = `${d.status || "DRAFT"} v${d.version || 1}`;
    els.schemaStatusPill.textContent = statusText;
    els.schemaStatusPill.className = "pill " + (d.status === "PUBLISHED" ? "pill-emerald" : "pill-neutral");
    renderFields();
  }

  function renderFields() {
    const fields = state.draft?.fields || [];
    els.fieldCount.textContent = String(fields.length);
    els.fieldsList.innerHTML = "";

    fields.forEach((f, idx) => {
      const row = document.createElement("div");
      row.className = "field-row";

      const nameInput = document.createElement("input");
      nameInput.type = "text";
      nameInput.value = f.name;
      nameInput.placeholder = "field_name";
      nameInput.setAttribute("aria-label", `Field ${idx + 1} name`);
      nameInput.addEventListener("input", (e) => {
        f.name = e.target.value;
        setDirty(true);
      });

      const typeSelect = document.createElement("select");
      typeSelect.setAttribute("aria-label", `Field ${idx + 1} Bubble type`);
      ["text", "number", "yes/no", "list of texts", "enum"].forEach((t) => {
        const opt = document.createElement("option");
        opt.value = t;
        opt.textContent = t;
        opt.selected = f.bubbleType === t;
        typeSelect.appendChild(opt);
      });
      typeSelect.addEventListener("change", (e) => {
        f.bubbleType = e.target.value;
        if (f.bubbleType === "enum" && (!f.enumValues || f.enumValues.length === 0)) {
          f.enumValues = ["option_a", "option_b"];
        }
        setDirty(true);
        renderFields();
      });

      const reqLabel = document.createElement("label");
      reqLabel.className = "checkbox-inline";
      const reqBox = document.createElement("input");
      reqBox.type = "checkbox";
      reqBox.checked = Boolean(f.required);
      reqBox.addEventListener("change", (e) => {
        f.required = e.target.checked;
        setDirty(true);
      });
      reqLabel.append(reqBox, document.createTextNode("Req"));

      const piiLabel = document.createElement("label");
      piiLabel.className = "checkbox-inline";
      const piiBox = document.createElement("input");
      piiBox.type = "checkbox";
      piiBox.checked = Boolean(f.piiMask);
      piiBox.addEventListener("change", (e) => {
        f.piiMask = e.target.checked;
        setDirty(true);
      });
      piiLabel.append(piiBox, document.createTextNode("PII"));

      const delBtn = document.createElement("button");
      delBtn.type = "button";
      delBtn.className = "btn btn-ghost btn-sm";
      delBtn.innerHTML = 'Remove<span class="visually-hidden"> ' + escapeHtml(f.name || "field") + "</span>";
      delBtn.disabled = fields.length <= 1;
      delBtn.addEventListener("click", () => {
        fields.splice(idx, 1);
        setDirty(true);
        renderFields();
      });

      row.append(nameInput, typeSelect, reqLabel, piiLabel, delBtn);

      if (f.bubbleType === "enum") {
        const enumInput = document.createElement("input");
        enumInput.type = "text";
        enumInput.className = "field-row-enum";
        enumInput.value = (f.enumValues || []).join(", ");
        enumInput.placeholder = "Allowed enum values (comma separated)";
        enumInput.setAttribute("aria-label", `Field ${idx + 1} enum values`);
        enumInput.addEventListener("input", (e) => {
          f.enumValues = e.target.value.split(",").map((x) => x.trim()).filter(Boolean);
          setDirty(true);
        });
        row.appendChild(enumInput);
      }

      els.fieldsList.appendChild(row);
    });
  }

  function syncDraftHeaderInputs() {
    if (!state.draft) return;
    state.draft.name = els.schemaName.value.trim();
    state.draft.slug = els.schemaSlug.value.trim().toLowerCase();
    state.draft.systemPrompt = els.schemaPrompt.value.trim();
  }

  async function saveDraft() {
    hideToast();
    syncDraftHeaderInputs();
    const { status, data } = await apiFetch("/api/schemas", {
      method: "POST",
      body: JSON.stringify({ action: "upsert", schema: state.draft })
    });
    if (status >= 400 || !data.ok) {
      showToast(data.errorMessage || "Schema validation failed.", "error");
      return;
    }
    state.activeSlug = data.schema.slug;
    state.apiConnectorJson = data.apiConnectorJson || "";
    state.ssaJs = data.ssaJs || "";
    setDirty(false);
    await loadSchemas(data.schema.slug);
    showToast(`Saved ${data.schema.name} draft (v${data.schema.version}).`, "success");
  }

  async function runPipeline() {
    hideToast();
    syncDraftHeaderInputs();
    if (!els.runtimePrompt.value.trim()) {
      showToast("Enter inbound text before running the pipeline.", "error");
      return;
    }

    state.busy = true;
    els.btnRun.disabled = true;
    els.runSpinner.hidden = false;
    els.runLabel.textContent = "Running";

    try {
      const plan = els.tenantPlan.value;
      const appId = els.bubbleAppId.value.trim() || "acme-crm-bubble";
      const userId = els.bubbleUserId.value.trim() || "usr_pro_2088";

      const { status, data } = await apiFetch("/api/execute", {
        method: "POST",
        headers: {
          "X-Bubble-App-Id": appId,
          "X-Bubble-User-Id": userId,
          "X-User-Plan": plan
        },
        body: JSON.stringify({
          schema: state.draft,
          prompt: els.runtimePrompt.value,
          provider: els.providerMode.value,
          faultMode: els.faultMode.value,
          restorePii: els.restorePii.checked
        })
      });

      renderExecutionResult(status, data);
      await loadSchemasLogsOnly();
    } catch (err) {
      showToast("Network error while calling /api/execute.", "error");
    } finally {
      state.busy = false;
      els.btnRun.disabled = false;
      els.runSpinner.hidden = true;
      els.runLabel.textContent = "Run Pipeline";
    }
  }

  async function loadSchemasLogsOnly() {
    const { data } = await apiFetch(`/api/schemas?slug=${encodeURIComponent(state.activeSlug)}`);
    if (data && data.ok) {
      state.logs = Array.isArray(data.logs) ? data.logs : [];
      state.apiConnectorJson = data.apiConnectorJson || state.apiConnectorJson;
      state.ssaJs = data.ssaJs || state.ssaJs;
      renderLogs();
    }
  }

  function renderExecutionResult(httpStatus, res) {
    const usage = res.usage || {};
    const pii = res.pii || {};
    const repairs = Array.isArray(res.repairsApplied) ? res.repairsApplied : [];

    const planLabel = String(usage.plan || els.tenantPlan.value).toUpperCase();
    const inTok = typeof res.inputTokens === "number" ? res.inputTokens : 0;
    const maxTok = typeof usage.maxInputTokens === "number" ? usage.maxInputTokens : null;
    els.metricPlan.textContent = maxTok ? `${planLabel} · ${inTok} / ${maxTok}` : planLabel;
    els.metricCredits.textContent =
      typeof usage.creditsRemaining === "number" && typeof usage.dailyLimit === "number"
        ? `${usage.creditsRemaining} / ${usage.dailyLimit}`
        : "-";
    els.metricLatency.textContent =
      typeof res.latencyMs === "number"
        ? `${res.latencyMs}ms / ${(usage.timeoutBudgetMs || 18000) / 1000}s`
        : "-";
    els.metricCounts.textContent = `${repairs.length} fixes · ${pii.maskedCount || 0} PII`;

    if (res.provider) {
      els.stageProviderBadge.textContent = res.failoverUsed
        ? `${res.provider} (failover)`
        : `${res.provider} · ${res.model || ""}`;
      els.stageProviderBadge.className = "pill " + (res.failoverUsed ? "pill-violet" : "pill-emerald");
    }

    // PII Vault Diff
    const findings = Array.isArray(pii.findings) ? pii.findings : [];
    els.piiSummaryPill.textContent = `${pii.maskedCount || 0} masked · ${pii.restoredCount || 0} restored`;
    els.piiSummaryPill.className = "pill " + ((pii.maskedCount || 0) > 0 ? "pill-violet" : "pill-neutral");
    els.piiFindingsBar.innerHTML = "";
    findings.forEach((f) => {
      const tag = document.createElement("span");
      tag.className = "pill pill-violet mono";
      tag.textContent = `${f.token} (${f.preview})`;
      els.piiFindingsBar.appendChild(tag);
    });
    els.piiMaskedPreview.textContent = pii.maskedPromptPreview || els.runtimePrompt.value;

    // Repair & Bubble Output
    els.repairTagsBar.innerHTML = "";
    repairs.forEach((r) => {
      const tag = document.createElement("span");
      tag.className = "pill pill-violet mono";
      tag.textContent = r;
      els.repairTagsBar.appendChild(tag);
    });

    els.rawOutputBox.textContent = res.rawModelOutput || "{}";

    if (httpStatus >= 400 || !res.ok) {
      els.repairStatusPill.textContent = res.errorCode || "ERROR";
      els.repairStatusPill.className = "pill pill-danger";
      els.repairedOutputBox.className = "code-box mono";
      els.repairedOutputBox.textContent = JSON.stringify(
        {
          ok: false,
          errorCode: res.errorCode,
          errorField: res.errorField || null,
          errorMessage: res.errorMessage
        },
        null,
        2
      );
      els.btnPublishSchema.disabled = true;
      showToast(`${res.errorCode || "Execution failed"}: ${res.errorMessage || "Review schema output."}`, "error");
      return;
    }

    els.repairStatusPill.textContent = repairs.length > 0 ? `Repaired (${repairs.length})` : "Schema Valid";
    els.repairStatusPill.className = "pill " + (repairs.length > 0 ? "pill-violet" : "pill-emerald");
    els.repairedOutputBox.className = "code-box code-box-valid mono";
    els.repairedOutputBox.textContent = JSON.stringify(res.data || {}, null, 2);

    state.lastRunSucceeded = true;
    els.btnPublishSchema.disabled = false;
  }

  async function publishSchema() {
    hideToast();
    syncDraftHeaderInputs();
    // Upsert latest draft fields first, then publish.
    await apiFetch("/api/schemas", {
      method: "POST",
      body: JSON.stringify({ action: "upsert", schema: state.draft })
    });
    const { status, data } = await apiFetch("/api/schemas", {
      method: "POST",
      body: JSON.stringify({ action: "publish", slug: state.draft.slug })
    });
    if (status >= 400 || !data.ok) {
      showToast(data.errorMessage || "Failed to publish schema.", "error");
      return;
    }
    state.apiConnectorJson = data.apiConnectorJson || "";
    state.ssaJs = data.ssaJs || "";
    setDirty(false);
    await loadSchemas(data.schema.slug);
    showToast(`Published ${data.schema.name} v${data.schema.version} to production contract.`, "success");
  }

  async function testWebhook() {
    els.webhookFeedback.textContent = "Validating callback URL...";
    els.webhookFeedback.className = "helper-note";
    const { status, data } = await apiFetch("/api/webhooks", {
      method: "POST",
      body: JSON.stringify({
        callbackUrl: els.webhookUrl.value.trim(),
        dryRun: true
      })
    });
    if (status >= 400 || !data.ok) {
      els.webhookStatusPill.textContent = data.errorCode || "Blocked";
      els.webhookStatusPill.className = "pill pill-danger";
      els.webhookFeedback.textContent = data.errorMessage || "Blocked by anti-SSRF policy.";
      els.webhookFeedback.className = "helper-note error";
      return;
    }
    els.webhookStatusPill.textContent = "Verified HTTPS";
    els.webhookStatusPill.className = "pill pill-emerald";
    els.webhookFeedback.textContent = "Callback target resolved to a public IP and passed HTTPS anti-SSRF verification.";
    els.webhookFeedback.className = "helper-note success";
  }

  function renderLogs() {
    if (!state.logs || state.logs.length === 0) {
      els.logsTbody.innerHTML = '<tr><td colspan="6" class="empty-cell">No runs recorded in this session yet.</td></tr>';
      return;
    }
    els.logsTbody.innerHTML = "";
    state.logs.slice(0, 8).forEach((entry) => {
      const tr = document.createElement("tr");
      const repairsLen = Array.isArray(entry.repairsApplied) ? entry.repairsApplied.length : 0;
      const cells = [
        `${entry.userId} (${entry.plan})`,
        entry.schemaSlug,
        entry.status,
        String(entry.piiMaskedCount || 0),
        String(repairsLen),
        `${entry.latencyMs || 0}ms`
      ];
      cells.forEach((txt, idx) => {
        const td = document.createElement("td");
        if (idx >= 3) td.className = "mono";
        td.textContent = txt;
        tr.appendChild(td);
      });
      els.logsTbody.appendChild(tr);
    });
  }

  function renderExportModalContent() {
    if (state.activeExportTab === "connector") {
      els.tabConnector.classList.add("active");
      els.tabConnector.setAttribute("aria-selected", "true");
      els.tabSsa.classList.remove("active");
      els.tabSsa.setAttribute("aria-selected", "false");
      els.exportCodeBox.textContent = state.apiConnectorJson || "{}";
    } else {
      els.tabSsa.classList.add("active");
      els.tabSsa.setAttribute("aria-selected", "true");
      els.tabConnector.classList.remove("active");
      els.tabConnector.setAttribute("aria-selected", "false");
      els.exportCodeBox.textContent = state.ssaJs || "";
    }
  }

  async function openExportModal() {
    syncDraftHeaderInputs();
    if (state.draft) {
      const { status, data } = await apiFetch("/api/schemas", {
        method: "POST",
        body: JSON.stringify({ action: "preview", schema: state.draft })
      });
      if (status < 400 && data.ok) {
        state.apiConnectorJson = data.apiConnectorJson || state.apiConnectorJson;
        state.ssaJs = data.ssaJs || state.ssaJs;
      }
    }
    renderExportModalContent();
    els.exportModal.hidden = false;
    els.btnCloseExport.focus();
  }

  function closeExportModal() {
    els.exportModal.hidden = true;
    els.btnOpenExport.focus();
  }

  // Event bindings
  document.querySelectorAll("[data-preset]").forEach((btn) => {
    btn.addEventListener("click", () => {
      const key = btn.getAttribute("data-preset");
      if (SAMPLE_PROMPTS[key]) {
        els.runtimePrompt.value = SAMPLE_PROMPTS[key];
      }
    });
  });

  [els.schemaName, els.schemaSlug, els.schemaPrompt].forEach((input) => {
    input.addEventListener("input", () => setDirty(true));
  });

  els.btnAddField.addEventListener("click", () => {
    if (!state.draft || state.draft.fields.length >= 25) {
      showToast("Schemas are capped at 25 fields.", "error");
      return;
    }
    state.draft.fields.push({
      name: "custom_field_" + (state.draft.fields.length + 1),
      bubbleType: "text",
      required: false,
      piiMask: false
    });
    setDirty(true);
    renderFields();
  });

  els.btnNewSchema.addEventListener("click", () => {
    const suffix = Math.random().toString(36).slice(2, 6);
    const fresh = {
      slug: `custom-contract-${suffix}`,
      name: `CustomContract_${suffix}`,
      description: "Custom Bubble.io API Connector contract",
      version: 1,
      status: "DRAFT",
      systemPrompt: "Extract structured fields from user input.",
      fields: [
        { name: "summary", bubbleType: "text", required: true, piiMask: false },
        { name: "score", bubbleType: "number", required: true, piiMask: false },
        { name: "approved", bubbleType: "yes/no", required: false, piiMask: false }
      ]
    };
    state.schemas.push(fresh);
    selectSchema(fresh, true);
    showToast("Created new draft schema. Save Draft to persist to Supabase.", "success");
  });

  els.btnSaveSchema.addEventListener("click", saveDraft);
  els.btnRun.addEventListener("click", runPipeline);
  els.btnPublishSchema.addEventListener("click", publishSchema);
  els.btnTestWebhook.addEventListener("click", testWebhook);

  els.btnOpenExport.addEventListener("click", openExportModal);
  els.btnCloseExport.addEventListener("click", closeExportModal);
  els.exportModal.addEventListener("click", (e) => {
    if (e.target === els.exportModal) closeExportModal();
  });
  document.addEventListener("keydown", (e) => {
    if (els.exportModal.hidden) return;
    if (e.key === "Escape") {
      closeExportModal();
      return;
    }
    if (e.key === "Tab") {
      const focusables = Array.from(
        els.exportModal.querySelectorAll('button:not([disabled]), [href], [tabindex]:not([tabindex="-1"])')
      );
      if (focusables.length === 0) return;
      const first = focusables[0];
      const last = focusables[focusables.length - 1];
      if (e.shiftKey && document.activeElement === first) {
        e.preventDefault();
        last.focus();
      } else if (!e.shiftKey && document.activeElement === last) {
        e.preventDefault();
        first.focus();
      }
    }
  });

  els.tabConnector.addEventListener("click", () => {
    state.activeExportTab = "connector";
    renderExportModalContent();
  });
  els.tabSsa.addEventListener("click", () => {
    state.activeExportTab = "ssa";
    renderExportModalContent();
  });

  els.btnCopyExport.addEventListener("click", async () => {
    const text = els.exportCodeBox.textContent || "";
    try {
      await navigator.clipboard.writeText(text);
      els.btnCopyExport.textContent = "Copied";
      setTimeout(() => {
        els.btnCopyExport.textContent = "Copy to Clipboard";
      }, 1500);
    } catch {
      showToast("Clipboard copy failed. Use Download File instead.", "error");
    }
  });

  els.btnDownloadExport.addEventListener("click", () => {
    const isConnector = state.activeExportTab === "connector";
    const content = els.exportCodeBox.textContent || "";
    const filename = isConnector
      ? `${state.activeSlug}-api-connector.json`
      : `${state.activeSlug}-bubble-ssa.js`;
    const blob = new Blob([content], { type: isConnector ? "application/json" : "text/javascript" });
    const url = URL.createObjectURL(blob);
    const a = document.createElement("a");
    a.href = url;
    a.download = filename;
    a.click();
    URL.revokeObjectURL(url);
  });

  els.tenantPlan.addEventListener("change", () => {
    if (els.tenantPlan.value === "free") {
      els.bubbleUserId.value = "usr_free_1042";
    } else if (els.tenantPlan.value === "pro") {
      els.bubbleUserId.value = "usr_pro_2088";
    } else {
      els.bubbleUserId.value = "usr_ent_9001";
    }
  });

  // Boot
  Promise.all([loadHealth(), loadSchemas("lead-qualification")]);
})();
