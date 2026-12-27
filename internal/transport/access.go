package transport

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"

	"example.com/tessora/internal/blob"
	"example.com/tessora/internal/compiler"
	"example.com/tessora/internal/interaction"
	"example.com/tessora/internal/kernel"
	"example.com/tessora/internal/registry"
	"example.com/tessora/internal/store"
)

// AccessHandler binds a trusted deployment scope, independent of the lab
// control API. Neither a lab bearer nor a worker session is a human login.
func AccessHandler(db store.Store, scope store.Principal, login http.Handler) http.Handler {
	return AccessWithAdapter(db, scope, login, nil)
}

// AccessWithAdapter accepts nil to omit the example card routes.
func AccessWithAdapter(db store.Store, scope store.Principal, login http.Handler, adapter interaction.Adapter) http.Handler {
	mux := new(apiMux)
	if login != nil {
		mux.Handle("/auth/", login)
	}
	route := func(method, path, op string) {
		mux.HandleFunc(method+" /v1/namespaces/{namespace}/"+path, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("Cache-Control", "no-store")
			if r.PathValue("namespace") != scope.Namespace {
				reject(w, 404, "HIDDEN_RESOURCE")
				return
			}
			var c store.Credentials
			if auth := r.Header.Get("Authorization"); auth != "" {
				c.Token, _ = strings.CutPrefix(auth, "Bearer ")
			} else if cookie, err := r.Cookie("__Host-tessora"); err == nil {
				c.Token = cookie.Value
				c.CookieWrite = method != "GET"
				c.CSRF = r.Header.Get("X-CSRF-Token")
			}
			if c.Token == "" {
				reject(w, 401, "UNAUTHENTICATED")
				return
			}
			key := r.Header.Get("Idempotency-Key")
			var studio store.StudioCommand
			var version store.VersionCommand
			var recovery store.RecoveryCommand
			var incident store.IncidentCommand
			var effect store.EffectCommand
			var rollout store.PackCommand
			var cmd store.HumanCommand
			var evidence store.EvidenceCommand
			var purchase store.PurchaseCommand
			var dst any = &cmd
			switch op {
			case "recoverWorkflow":
				dst = &recovery
			case "reviewIncidents":
				dst = &incident
			case "reviewEffects":
				dst = &effect
			case "managePacks":
				dst = &rollout
			case "workflowVersions":
				dst = &version
			case "changePackage", "comparePackage", "createDraft", "patchDraft", "importDraft", "designDraft", "simulateDraft":
				dst = &studio
			case "changePurchase":
				dst = &purchase
			case "uploadGrant", "stageArtifact", "verifyArtifact", "createCase", "replaceDocument":
				dst = &evidence
			}
			if method == "POST" {
				b, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 64<<10))
				if err != nil || key == "" || !registry.Decode(op, b, dst) {
					reject(w, 422, "INVALID_SCHEMA")
					return
				}
			}
			var out any
			var err error
			id := r.PathValue("id")
			switch op {
			case "recoverWorkflow":
				out, err = db.RecoverWorkflow(r.Context(), scope, c, id, key, recovery)
			case "reviewIncidents":
				out, err = db.ReviewIncidents(r.Context(), scope, c, key, incident)
			case "reviewEffects":
				out, err = db.ReviewEffects(r.Context(), scope, c, key, effect)
			case "managePacks":
				out, err = db.ManagePacks(r.Context(), scope, c, key, rollout)
			case "workflowVersions":
				out, err = db.Versions(r.Context(), scope, c, id, key, version)
			case "registry", "capabilities", "changePackage", "comparePackage", "createDraft", "importDraft", "patchDraft", "getDraft", "inspectRun", "designDraft", "simulateDraft":
				if op == "capabilities" {
					studio.Text = r.URL.Query().Get("text")
					studio.InputType = r.URL.Query().Get("inputType")
				}
				out, err = db.Studio(r.Context(), scope, c, op, id, key, studio)
			case "getChatCard", "openChatSession", "claimChatTask", "decideChatTask":
				session := r.Header.Get("NewChat-Session")
				action := map[string]string{"getChatCard": "getHumanTask", "openChatSession": "openActionSession", "claimChatTask": "claimHumanTask", "decideChatTask": "decide"}[op]
				if op == "getChatCard" || op == "openChatSession" {
					session = ""
				} else if session == "" {
					err = store.ErrDenied
					break
				}
				out, err = db.Human(r.Context(), scope, c, action, id, key, session, cmd)
				if err == nil && op == "getChatCard" {
					out = adapter(interaction.View(out.(store.TaskView)))
				}
			case "getPurchase", "changePurchase":
				out, err = db.Purchase(r.Context(), scope, c, op, id, key, purchase)
			case "uploadGrant", "stageArtifact", "verifyArtifact", "createCase", "replaceDocument", "resolveCase":
				out, err = db.Evidence(r.Context(), scope, c, op, id, key, evidence)
			case "uploadBytes":
				b, e := io.ReadAll(http.MaxBytesReader(w, r.Body, blob.MaxSize))
				if e != nil || r.Header.Get("Content-Type") != "text/plain" {
					reject(w, 422, "INVALID_SCHEMA")
					return
				}
				out, err = db.Upload(r.Context(), scope, c, id, b)
			case "downloadBytes", "getArtifactHandle", "getBid", "resolveHandle":
				out, err = db.Resource(r.Context(), scope, c, op, r.PathValue("rfq"), id)
			default:
				out, err = db.Human(r.Context(), scope, c, op, id, key, r.Header.Get("NewChat-Session"), cmd)
			}
			if err != nil {
				if d, ok := err.(*compiler.Diagnostic); ok {
					w.WriteHeader(422)
					json.NewEncoder(w).Encode(store.Object{"diagnostics": []any{d}})
					return
				}
				switch err {
				case store.ErrUnauthenticated:
					reject(w, 401, err.Error())
				case store.ErrDenied:
					reject(w, 403, err.Error())
				case store.ErrHidden:
					reject(w, 404, err.Error())
				case kernel.ErrConflict, store.ErrReused, store.ErrEvidence, store.ErrVersionReader:
					reject(w, 409, err.Error())
				case kernel.ErrInput:
					reject(w, 422, err.Error())
				default:
					reject(w, 503, "UNAVAILABLE")
				}
				return
			}
			if op == "downloadBytes" {
				w.Header().Set("Content-Type", "text/plain")
				w.Header().Set("X-Content-Type-Options", "nosniff")
				w.Header().Set("Content-Disposition", "attachment")
				w.Write(out.([]byte))
				return
			}
			switch op {
			case "openChatSession", "openActionSession", "uploadGrant", "stageArtifact", "createCase", "replaceDocument":
				w.WriteHeader(201)
			}
			json.NewEncoder(w).Encode(out)
		})
	}
	if adapter != nil {
		route("GET", "newchat/cards/{id}", "getChatCard")
		route("POST", "newchat/cards/{id}/action-sessions", "openChatSession")
		route("POST", "newchat/cards/{id}/claim", "claimChatTask")
		route("POST", "newchat/cards/{id}/decisions", "decideChatTask")
	}
	route("POST", "drafts/{id}/design", "designDraft")
	route("POST", "drafts/{id}/simulate", "simulateDraft")
	route("GET", "human-tasks", "listHumanTasks")
	route("GET", "human-tasks/{id}", "getHumanTask")
	route("POST", "human-tasks/{id}/claim", "claimHumanTask")
	route("POST", "human-tasks/{id}/decisions", "decide")
	route("POST", "human-tasks/{id}/action-sessions", "openActionSession")
	if db.Pack.Extensions().Has("procurement.purchase") {
		route("GET", "rfqs/{rfq}/bids/{id}", "getBid")
	}
	route("GET", "artifacts/{id}", "getArtifactHandle")
	route("GET", "read-handles/{id}", "resolveHandle")
	route("POST", "upload-grants", "uploadGrant")
	route("POST", "artifacts/staging", "stageArtifact")
	route("PUT", "uploads/{id}", "uploadBytes")
	route("POST", "artifacts/{id}/commit", "verifyArtifact")
	route("GET", "downloads/{id}", "downloadBytes")
	route("POST", "cases", "createCase")
	route("POST", "cases/{id}/documents", "replaceDocument")
	route("GET", "cases/{id}", "resolveCase")
	if db.Pack.Extensions().Has("procurement.purchase") {
		route("GET", "cases/{id}/procurement", "getPurchase")
		route("POST", "cases/{id}/procurement", "changePurchase")
	}
	route("GET", "capabilities", "capabilities")
	route("GET", "registry", "registry")
	route("POST", "registry/compare", "comparePackage")
	route("POST", "registry", "changePackage")
	route("POST", "drafts", "createDraft")
	route("GET", "drafts/{id}", "getDraft")
	if db.PackCatalog != nil {
		route("POST", "registry/packs", "managePacks")
	}
	if db.WorkflowRecovery {
		route("POST", "registry/runs/{id}/recovery", "recoverWorkflow")
		if db.ReconciliationKey != "" {
			route("POST", "registry/incidents", "reviewIncidents")
			route("POST", "registry/effects", "reviewEffects")
		}
	}
	if db.WorkflowVersions {
		route("POST", "drafts/{id}/versions", "workflowVersions")
	}
	route("POST", "drafts/import", "importDraft")
	route("POST", "drafts/{id}/patch", "patchDraft")
	mux.HandleFunc("GET /v1/namespaces/{namespace}/studio/{$}", studioAssets(scope.Namespace))
	mux.HandleFunc("GET /v1/namespaces/{namespace}/studio/{file}", studioAssets(scope.Namespace))
	route("GET", "studio/runs/{id}", "inspectRun")
	return mux
}
