package handler

import (
	"context"
	"net/http"

	"github.com/go-chi/chi/v5"
	chimw "github.com/go-chi/chi/v5/middleware"
	"github.com/google/uuid"

	"lykeion/server/internal/flow"
	"lykeion/server/internal/middleware"
	"lykeion/server/internal/plan"
	"lykeion/server/internal/service"
	"lykeion/server/internal/workspacemcp"
)

func NewRouter(h *H) http.Handler {
	if h.MCPBroker == nil {
		h.MCPBroker = &workspacemcp.Broker{Store: h.Store, Keys: h.Connectors}
	}
	if h.AgentRuns != nil {
		h.AgentRuns.Keys = h.Connectors
		h.AgentRuns.ReplaysLeanOnly = flow.ReplaysLeanOnly
		attemptEnded := h.AgentRuns.OnAttemptEnded
		h.AgentRuns.OnAttemptEnded = func(ws, run uuid.UUID, attempt int32) {
			h.MCPBroker.CloseAttempt(ws, run, attempt)
			if attemptEnded != nil {
				attemptEnded(ws, run, attempt)
			}
		}
		previous := h.AgentRuns.OnSettlement
		legacy := h.AgentRuns.OnSettled
		h.AgentRuns.OnSettlement = func(ctx context.Context, event service.Settlement) error {
			h.MCPBroker.CloseRun(event.AgentRun.WorkspaceID, event.AgentRun.ID)
			if previous != nil {
				return previous(ctx, event)
			}
			if legacy != nil {
				legacy(ctx, event.AgentRun)
			}
			return nil
		}
	}
	r := chi.NewRouter()
	r.Use(chimw.RequestID, chimw.Recoverer, middleware.RequestBounds, middleware.MobileAdmission(h.Store))

	r.With(hiddenServiceCredential, middleware.Auth(h.Store, h.JWT), personalOnly).Get("/api/daemon/runs/{run}/services/{id}", h.daemonService)
	r.Post("/api/webhooks/github", h.githubWebhook)
	r.Post("/api/webhooks/stripe", h.stripeWebhook)
	r.Post("/api/webhooks/apple", h.appleWebhook)
	r.Post("/api/webhooks/autoresearch/{token}", h.autoresearchWebhook)
	r.Get("/api/github/setup", h.setupGitHub)
	r.Get("/health", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(204) })
	r.Get("/readyz", h.readyz)
	r.Post("/api/contact-sales", h.contactSales)
	r.Post("/auth/mobile/logout", h.mobileLogout)
	r.Post("/auth/mobile/send-code", h.sendCode)
	r.Post("/auth/mobile/verify-code", h.verifyCode)
	r.Post("/auth/mobile/google", h.mobileGoogleExchange)
	r.Post("/auth/mobile/google/id-token", h.mobileGoogleIDToken)
	r.Post("/auth/mobile/apple", h.mobileApple)
	r.Get("/auth/app-return", h.appReturn)
	r.Get("/.well-known/apple-app-site-association", h.appleAppSiteAssociation)
	r.Get("/.well-known/assetlinks.json", h.assetLinks)
	r.Post("/auth/send-code", h.sendCode)
	r.Post("/auth/verify-code", h.verifyCode)
	r.Post("/auth/logout", h.logout)
	// Desktop Google handoff is disabled until the browser confirms the intended device.
	r.Get("/auth/google", h.googleStart)
	r.Get("/auth/google/callback", h.googleCallback)

	if h.Lab != nil {
		// Run admission checks the selected harness. The shared lab endpoint
		// authorizes the running attempt independently of its CLI provider.
		r.With(middleware.AgentRunAuth(h.Store), middleware.RequireScope(service.ScopeAristotle)).Handle("/mcp/lab", h.Lab)
	}
	if h.Sources != nil {
		r.With(middleware.AgentRunAuth(h.Store), middleware.RequireScope(service.ScopeRole, service.ScopeReport, service.ScopeCoresearch)).Handle("/mcp/sources", h.Sources)
	}

	r.Route("/api/run/coresearch", func(r chi.Router) {
		r.Use(middleware.AgentRunAuth(h.Store), middleware.RequireScope(service.ScopeCoresearch))
		r.Get("/research-directory", h.coresearchResearchDirectory)
		r.Post("/cells", h.coresearchCells)
		r.Get("/cells/{id}", h.coresearchCells)
		r.Post("/paper/build", h.coresearchBuilds)
		r.Get("/paper/build/{id}", h.coresearchBuilds)
		r.Post("/paper/edit", h.coresearchPaper)
		r.Get("/paper/*", h.coresearchPaper)
		r.Post("/runs", h.coresearchRuns)
		r.Get("/runs/{key}", h.coresearchRuns)
		r.Post("/environment", h.coresearchEnvironment)
		r.Get("/environment/{id}", h.coresearchEnvironment)
		r.Get("/files", h.coresearchRunFiles)
		r.Get("/files/content", h.coresearchRunFiles)
		r.Post("/files", h.uploadCoresearchFile)
	})
	r.Route("/api/role", func(r chi.Router) {
		r.Use(middleware.AgentRunAuth(h.Store))
		r.Group(func(r chi.Router) {
			r.Use(middleware.RequireScope(service.ScopeRole))
			r.Post("/records", h.createRecord)
			r.Get("/records", h.listRecords)
			r.Post("/members", h.askMember)
			r.Get("/members/{ticket}", h.memberResult)
			r.Get("/calls", h.listCalls)
			r.Get("/runs", h.listRuns)
			r.Post("/blobs", h.putBlob)
			r.Get("/blobs/{sha}", h.getBlob)
			r.Get("/outputs/by-name", h.roleOutputByName)
			r.Get("/outputs", h.roleOutputCatalog)
		})
		// A rerun reads study attachments and its pinned input outputs.
		r.With(middleware.RequireScope(service.ScopeRole, service.ScopeRerun)).Get("/outputs/{key}", h.roleOutput)
		r.With(middleware.RequireScope(service.ScopeRole, service.ScopeRerun)).Get("/attachments/{id}", h.roleAttachment)
		r.With(middleware.RequireScope(service.ScopeRole, service.ScopeRerun)).Post("/outputs", h.uploadOutput)
		// Only the daemon's tool door holds a call token; the agent's cannot record.
		r.With(middleware.RequireScope(service.ScopeCall, service.ScopeCoresearchConnector)).Post("/calls", h.postCall)
		r.With(middleware.RequireScope(service.ScopeCall)).Post("/runs", h.postRun)
		r.With(middleware.RequireScope(service.ScopeCall)).Put("/python", h.putPython)
		r.With(middleware.RequireScope(service.ScopeCall, service.ScopeCoresearchConnector)).Post("/mcp-servers/{id}/tools", h.workspaceMCPTools)
		r.With(middleware.RequireScope(service.ScopeCall, service.ScopeCoresearchConnector)).Post("/mcp-servers/{id}/call", h.workspaceMCPCall)
		r.With(middleware.RequireScope(service.ScopeRole, service.ScopeReport)).Post("/tools", h.postTools)
		r.With(middleware.RequireScope(service.ScopeReport)).Post("/report", h.autoresearchReport)

	})

	r.Group(func(r chi.Router) {
		r.Use(middleware.Auth(h.Store, h.JWT))
		r.Use(middleware.PlanGate(h.Store, func() *plan.Service { return h.Plan }))
		if h.Hub != nil {
			r.Get("/ws", h.Hub.ServeWS)
		}
		r.Route("/api/daemon", func(r chi.Router) {
			r.Use(personalOnly)
			r.Get("/workspaces", h.listWorkspaces)
			if h.Hub != nil {
				r.Get("/ws", h.Hub.ServeDaemonWS)
			}
			r.Post("/coresearch/builds/{id}/start", h.daemonCoresearchBuild)
			r.Post("/coresearch/builds/{id}/finish", h.daemonCoresearchBuildFinish)
			r.Get("/coresearch/builds/{id}/status", h.daemonCoresearchBuild)
			r.Post("/coresearch/builds/{id}/heartbeat", h.daemonCoresearchBuild)
			r.Post("/coresearch/claim", h.daemonCoresearchClaim)
			r.Post("/coresearch/cells/{id}/start", h.daemonCoresearchCell)
			r.Post("/coresearch/cells/{id}/finish", h.daemonCoresearchCell)
			r.Post("/coresearch/runs/{id}/finish", h.daemonCoresearchRunFinish)
			r.Post("/coresearch/setups/{id}/finish", h.daemonCoresearchSetup)
			r.Post("/coresearch/chats/{chat}/kernel", h.daemonCoresearchKernel)
			r.Get("/coresearch/chats/{chat}/files", h.daemonCoresearchFiles)
			r.Get("/coresearch/chats/{chat}/status", h.daemonCoresearchChatStatus)
			r.Get("/coresearch/blobs/{sha}", h.daemonCoresearchBlob)
			r.Get("/coresearch/{kind}/{id}/status", h.daemonCoresearchStatus)
			r.Post("/coresearch/{kind}/{id}/heartbeat", h.daemonCoresearchStatus)
			r.Post("/register", h.daemonRegister)
			r.Post("/heartbeat", h.daemonHeartbeat)
			r.Post("/runtimes/{id}/health", h.daemonRuntimeHealth)
			r.Post("/runtimes/{id}/local-skills", h.claimRuntimeSkills("list"))
			r.Post("/runtimes/{id}/local-skills/import", h.claimRuntimeSkills("import"))
			r.Post("/runtimes/{id}/local-skills/{requestId}/result", h.reportRuntimeSkills("list"))
			r.Post("/runtimes/{id}/local-skills/import/{requestId}/result", h.reportRuntimeSkills("import"))
			r.Post("/agent-runs/claim", h.daemonClaim)
			r.Post("/agent-runs/{id}/prepare-lease", h.daemonPrepare())
			r.Post("/agent-runs/{id}/start", h.daemonStart())
			r.Post("/agent-runs/{id}/messages", h.daemonMessages())
			r.Post("/agent-runs/{id}/hand-in", h.daemonHandIn)
			r.Post("/reruns/{id}/result", h.daemonRerunResult)
			r.Post("/agent-runs/{id}/complete", h.daemonSettle(true))
			r.Post("/agent-runs/{id}/fail", h.daemonSettle(false))
			r.Get("/agent-runs/{id}/status", h.daemonStatus)
			r.Get("/agent-runs/{id}/comments", h.daemonComments)
			r.Post("/agent-runs/{id}/comments/launch", h.daemonCommentLaunch)
			r.Post("/agent-runs/{id}/comments/ack", h.daemonCommentAck)
			r.Post("/agent-runs/{id}/comments/release", h.daemonCommentRelease)
			r.Post("/agent-runs/{id}/cancel-ack", h.daemonCancelAck())
		})
		// Cancel opens its own service transaction; keep it outside Scope's transaction.
		r.Post("/api/agent-runs/{id}/cancel", h.cancelAgentRun)
		r.Post("/api/autoresearch/{id}/run", h.runAutoresearch)
		r.Post("/api/cards/{id}/pull-requests", h.linkStudyPR)
		r.Post("/api/cards/{id}/stop", h.stopCard)
		r.Post("/api/cards/{id}/reopen", h.reopenCard)
		r.Post("/api/cards/{id}/redo", h.redoCard)
		r.Post("/api/decisions/{id}/decide", h.decideDecision)
		r.Post("/api/decisions/{id}/answers", h.answerDecision)

		r.Put("/api/runtimes/{id}/sharing", h.setRuntimeSharing)

		// Runtime skill jobs own their transactions, including the final upload fence.
		r.Post("/api/runtimes/{id}/local-skills", h.initiateRuntimeSkills("list"))
		r.Post("/api/runtimes/{id}/local-skills/import", h.initiateRuntimeSkills("import"))
		r.Get("/api/runtimes/{id}/local-skills/{requestId}", h.getRuntimeSkills("list"))
		r.Get("/api/runtimes/{id}/local-skills/import/{requestId}", h.getRuntimeSkills("import"))
		// Skill services own their transactions so blob I/O stays outside database locks.
		r.Put("/api/availability/{kind}/{id}", h.setAvailability)
		r.Get("/api/skills", h.listSkills)
		r.Get("/api/skills/{id}", h.getSkill)
		r.Get("/api/skills/{id}/files", h.getSkillFile)
		r.Post("/api/skills", h.createSkill)
		r.Post("/api/skills/import", h.importSkill)
		r.Patch("/api/skills/{id}", h.updateSkill)
		r.Delete("/api/skills/{id}", h.deleteSkill)

		// MCP services own their transactions and recheck current administrator authority.
		r.Get("/api/mcp-servers", h.listWorkspaceMCP)
		r.Post("/api/mcp-servers", h.saveWorkspaceMCP(true))
		r.Put("/api/mcp-servers/{id}", h.saveWorkspaceMCP(false))
		r.Delete("/api/mcp-servers/{id}", h.deleteWorkspaceMCP)

		// Plugins are catalog connectors the service manages. The callback is a browser navigation, so it authenticates by the session cookie
		// and takes its workspace from the signed state.
		r.Get("/api/plugins", h.listPlugins)
		r.Post("/api/plugins/{slug}/oauth/start", h.startPluginOAuth)
		r.Get("/api/plugins/oauth/callback", h.pluginOAuthCallback)
		r.Put("/api/plugins/{slug}/credentials", h.savePluginCredentials)
		r.Delete("/api/plugins/{slug}", h.deletePlugin)

		// Team creation reads selected folders and writes the pack blob before its transaction.
		// The upload checks membership itself and streams its body to storage.
		r.Post("/api/attachments", h.uploadAttachment)
		r.Post("/api/coresearch/projects/{project}/files", h.uploadCoresearchFile)
		r.Post("/api/coresearch/projects/{project}/versions/{seq}/restore", h.restoreCoresearchPaper)
		r.Get("/api/coresearch/projects/{project}/docs/{file}", h.openCoresearchDoc)
		r.Delete("/api/coresearch/projects/{project}/files/{file}", h.deleteCoresearchFile)
		r.Post("/api/coresearch/projects/{project}/docs/{file}/cursor", h.coresearchDocPresence)
		r.Get("/api/coresearch/projects/{project}/docs/{file}/presence", h.coresearchDocPresence)
		r.Get("/api/coresearch/projects/{project}/files/{file}/versions/{n}/content", h.downloadCoresearchFile)
		r.Post("/api/coresearch/projects/{project}/builds", h.coresearchBuilds)
		r.Get("/api/coresearch/projects/{project}/builds", h.coresearchBuilds)
		r.Get("/api/coresearch/projects/{project}/builds/{asset}", h.coresearchBuilds)
		r.Get("/api/coresearch/projects/{project}/chats/{chat}/cells/{cell}/outputs", h.coresearchCellOutputs)
		r.Get("/api/researches/{id}/coresearch/{conversation}/artifacts/{file}", h.downloadResearchCoresearchArtifact)
		r.Get("/api/cards/{id}/attachments/{aid}", h.downloadAttachment)
		r.Get("/api/cards/{id}/comments/{comment}/attachments/{aid}", h.downloadCommentAttachment)
		r.Get("/api/cards/{id}/outputs/{key}", h.downloadOutput)
		r.Get("/api/study-runs/{card}/{stage}/{round}/outputs/{output}", h.previewStudyRunOutput)
		r.Post("/api/teams", h.createTeam)
		r.Patch("/api/teams/{id}", h.updateTeamSettings)
		r.Post("/api/teams/{id}/skills", h.saveTeamSkills)
		r.Post("/api/teams/{id}/connectors", h.saveTeamConnectors)
		r.Post("/api/teams/{id}/duplicate", h.duplicateTeam)

		r.Post("/api/feedback", h.sendFeedback)
		r.Get("/api/me", h.me)
		r.Patch("/api/me", h.updateMe)
		r.Delete("/api/me", h.deleteAccount)
		r.Get("/api/me/research-profile", h.getAccountResearchProfile)
		r.Put("/api/me/research-profile", h.saveResearchProfileDraft)
		r.Put("/api/me/research-profile/save", h.saveResearchProfile)
		r.Post("/api/me/research-profile/publish", h.publishResearchProfileChanges)
		r.Put("/api/me/typesafe-key", h.putTypesafeKey)
		r.Delete("/api/me/typesafe-key", h.deleteTypesafeKey)
		r.Post("/api/cli-token", h.cliToken)
		r.With(personalOnly).Post("/api/daemon/storage", h.reportStorage)
		// Daemons from before v0.2.9 post here; a proxy that forwards only /api/* drops it.
		r.With(personalOnly).Post("/daemon/storage", h.reportStorage)
		r.Get("/api/tokens", h.listTokens)
		r.Post("/api/tokens", h.createToken)
		r.Delete("/api/tokens/{id}", h.revokeToken)

		r.Get("/api/laboratories", h.listLaboratories)
		r.Get("/api/workspaces", h.listWorkspaces)
		r.Post("/api/workspaces", h.createWorkspace)
		r.Post("/api/invitations/{token}/accept", h.acceptInvitation)
		r.Get("/api/shared/{token}", h.sharedSnapshot)
		r.Route("/api/workspaces/{id}", func(r chi.Router) {
			// The logo routes check membership themselves, outside Scope's
			// transaction, because they call storage.
			r.Put("/logo", h.putLogo)
			r.Get("/logo", h.getLogo)
			// So do the plan routes and deletion, because they call Stripe.
			r.Get("/plan", h.getPlan)
			r.Post("/plan/checkout", h.planCheckout)
			r.Post("/plan/portal", h.planPortal)
			r.Post("/plan/refresh", h.planRefresh)
			r.Post("/plan/apple/prepare", h.planApplePrepare)
			r.Post("/plan/apple", h.planAppleSubmit)
			r.Put("/plan/jev", h.planSetJev)
			r.Delete("/", h.deleteWorkspace)
			r.Group(func(r chi.Router) {
				r.Use(middleware.Scope(h.Store, middleware.FromURL("id")))
				r.Get("/", h.getWorkspace)
				r.With(middleware.RequireAdmin).Patch("/", h.updateWorkspace)
				r.With(middleware.RequireOwner).Patch("/settings", h.setSettings)
				r.Get("/addons", h.listAddons)
				r.With(middleware.RequireOwner).Patch("/addons/{column}", h.setAddon)
				r.Get("/members", h.listMembers)
				r.Get("/members/{user}/research-profile", h.getMemberResearchProfile)
				r.Put("/research-profile", h.shareResearchProfile)
				r.Delete("/research-profile", h.unshareResearchProfile)
				r.With(middleware.RequireAdmin).Patch("/members/{user}", h.setMemberRole)
				r.With(middleware.RequireAdmin).Delete("/members/{user}", h.removeMember)
				r.With(middleware.RequireAdmin).Get("/invitations", h.listInvitations)
				r.With(middleware.RequireAdmin).Post("/invitations", h.createInvitation)
				r.With(middleware.RequireAdmin).Delete("/invitations/{inv}", h.revokeInvitation)
				r.Post("/leave", h.leave)
			})
		})

		r.Get("/api/lab/chats/{id}/messages", h.listLabMessages)
		r.Post("/api/coresearch/conversations", h.acceptAristotleTurn)
		r.Post("/api/coresearch/conversations/{conversation}/turns", h.acceptAristotleTurn)
		r.Post("/api/coresearch/uploads", h.uploadCoresearchAttachment)
		r.Post("/api/coresearch/projects/{project}/chats/{chat}/turns", h.coresearchTurn)
		// Drafting a paper reads output blobs and writes project blobs outside its transactions.
		r.Post("/api/cards/{id}/paper", h.cardPaper)
		r.Post("/api/cards/{id}/paper/{project}", h.cardPaperAdd)
		r.Group(func(r chi.Router) {
			r.Use(middleware.Scope(h.Store, middleware.FromHeader))
			r.Get("/api/mobile/machines", h.mobileMachines)
			r.Patch("/api/mobile/machines/{id}/name", h.renameMobileMachine)
			r.Get("/api/mobile/studies", h.mobileStudies)
			r.Get("/api/mobile/study-runs/{card}/{stage}/{round}/steps", h.mobileStudyRunSteps)
			r.Get("/api/mobile/coresearch", h.mobileAristotleConversations)
			r.Get("/api/mobile/coresearch/{conversation}/messages", h.mobileAristotleMessages)
			r.Get("/api/mobile/availability", h.mobileAvailability)
			r.Get("/api/mobile/study-suggestions", h.listStudySuggestions)
			r.Put("/api/mobile/devices", h.registerDevice)
			r.Delete("/api/mobile/devices/{token}", h.forgetDevice)
			r.Get("/api/lab/chats", h.listLabChats)
			r.Post("/api/lab/chats", h.createLabChat)
			r.Delete("/api/lab/chats/{id}", h.deleteLabChat)
			r.Post("/api/lab/chats/{id}/questions", h.askLabQuestion)
			r.Post("/api/lab/chats/{id}/questions/{question}/cancel", h.cancelManualDraftQuestion)
			r.Get("/api/lab/chats/{id}/draft", h.getManualDraft)
			r.Put("/api/lab/chats/{id}/draft", h.saveManualDraft)
			r.Post("/api/lab/chats/{id}/archive", h.archiveManualDraft)
			r.Post("/api/lessons/{id}/flag", h.flagLabLesson)
			r.Post("/api/coresearch/bootstrap", h.bootstrapAristotle)
			r.Get("/api/coresearch/conversations", h.listCoresearchConversations)
			r.Patch("/api/coresearch/conversations/{conversation}", h.updateCoresearchConversation)
			r.Delete("/api/coresearch/conversations/{conversation}", h.deleteCoresearchConversation)
			r.Get("/api/coresearch/templates", h.coresearchTemplates)
			r.Get("/api/coresearch/projects", h.listCoresearchProjects)
			r.Post("/api/coresearch/projects", h.createCoresearchProject)
			r.Get("/api/coresearch/projects/{project}", h.getCoresearchProject)
			r.Patch("/api/coresearch/projects/{project}", h.renameCoresearchProject)
			r.Post("/api/coresearch/projects/{project}/archive", h.archiveCoresearchProject)
			r.Get("/api/coresearch/projects/{project}/members", h.listCoresearchMembers)
			r.Post("/api/coresearch/projects/{project}/members", h.setCoresearchMember)
			r.Delete("/api/coresearch/projects/{project}/members/{user}", h.deleteCoresearchMember)
			r.Get("/api/coresearch/projects/{project}/versions", h.coresearchPaperVersions)
			r.Get("/api/coresearch/projects/{project}/docs/{file}/comments", h.coresearchComments)
			r.Post("/api/coresearch/projects/{project}/docs/{file}/comments", h.coresearchComments)
			r.Post("/api/coresearch/projects/{project}/comments/{comment}/resolve", h.coresearchComments)
			r.Delete("/api/coresearch/projects/{project}/comments/{comment}", h.coresearchComments)
			r.Get("/api/coresearch/projects/{project}/docs/{file}/changes", h.coresearchChanges)
			r.Post("/api/coresearch/projects/{project}/changes/{change}/keep", h.coresearchChanges)
			r.Post("/api/coresearch/projects/{project}/changes/{change}/undo", h.coresearchChanges)
			r.Get("/api/coresearch/projects/{project}/files", h.listCoresearchFiles)
			r.Patch("/api/coresearch/projects/{project}/files/{file}", h.renameCoresearchFile)
			r.Get("/api/coresearch/projects/{project}/docs/{file}/steps", h.coresearchDocSteps)
			r.Post("/api/coresearch/projects/{project}/docs/{file}/steps", h.coresearchDocSteps)
			r.Get("/api/coresearch/projects/{project}/files/{file}/versions", h.coresearchVersions)
			r.Post("/api/coresearch/projects/{project}/chats/{chat}/cells", h.coresearchCells)
			r.Get("/api/coresearch/projects/{project}/chats/{chat}/cells", h.coresearchCells)
			r.Get("/api/coresearch/projects/{project}/compute", h.coresearchCompute)
			r.Post("/api/coresearch/projects/{project}/chats/{chat}/kernel", h.coresearchKernel)
			r.Post("/api/coresearch/projects/{project}/runs", h.coresearchRuns)
			r.Get("/api/coresearch/projects/{project}/runs", h.coresearchRuns)
			r.Get("/api/coresearch/projects/{project}/runs/{key}", h.coresearchRuns)
			r.Post("/api/coresearch/projects/{project}/runs/{key}/rerun", h.coresearchRuns)
			r.Get("/api/coresearch/projects/{project}/environment", h.coresearchEnvironment)
			r.Post("/api/coresearch/projects/{project}/environment", h.coresearchEnvironment)
			r.Get("/api/coresearch/projects/{project}/chats", h.listCoresearchChats)
			r.Post("/api/coresearch/projects/{project}/chats", h.createCoresearchChat)
			r.Get("/api/coresearch/projects/{project}/chats/{chat}/messages", h.coresearchMessages)
			r.Get("/api/coresearch/projects/{project}/chats/{chat}/turns/{run}/steps", h.coresearchSteps)
			r.Post("/api/coresearch/projects/{project}/chats/{chat}/turns/{run}/cancel", h.cancelCoresearchTurn)
			r.Post("/api/coresearch/projects/{project}/chats/{chat}/comments", h.coresearchComment)
			r.Post("/api/coresearch/projects/{project}/chats/{chat}/release", h.releaseCoresearchChat)

			r.Get("/api/autoresearch", h.listAutoresearches)
			r.Post("/api/autoresearch", h.createAutoresearch)
			r.Post("/api/autoresearch/with-trigger", h.createAutoresearchWithTrigger)
			r.Get("/api/autoresearch/{id}", h.getAutoresearch)
			r.Patch("/api/autoresearch/{id}", h.updateAutoresearch)
			r.Delete("/api/autoresearch/{id}", h.deleteAutoresearch)
			r.Post("/api/autoresearch/{id}/pause", h.setAutoresearchStatus("paused"))
			r.Post("/api/autoresearch/{id}/resume", h.setAutoresearchStatus("active"))
			r.Get("/api/autoresearch/{id}/runs", h.listAutoresearchRuns)
			r.Get("/api/autoresearch-runs/{id}", h.getAutoresearchRun)
			r.Post("/api/autoresearch/{id}/triggers", h.createTrigger)
			r.Patch("/api/autoresearch/{id}/triggers/{trigger}", h.setTriggerEnabled)
			r.Delete("/api/autoresearch/{id}/triggers/{trigger}", h.deleteTrigger)
			r.Put("/api/autoresearch/{id}/collaborators/{user}", h.people(true, true))
			r.Delete("/api/autoresearch/{id}/collaborators/{user}", h.people(true, false))
			r.Put("/api/autoresearch/{id}/subscribers/{user}", h.people(false, true))
			r.Delete("/api/autoresearch/{id}/subscribers/{user}", h.people(false, false))

			r.Get("/api/storage", h.getStorage)
			r.Get("/api/analytics", h.analytics)
			r.Get("/api/machines/{daemon_id}/colleagues", h.machineColleagues)
			r.Get("/api/runtimes", h.listRuntimes)
			r.Patch("/api/runtimes/{id}", h.patchRuntime)
			r.Delete("/api/runtimes/{id}", h.deleteRuntime)
			r.Get("/api/agent-runs/{id}", h.getAgentRun)
			r.Get("/api/agent-runs/{id}/messages", h.agentRunMessages)
			r.Get("/api/researches", h.listResearches)
			r.Post("/api/researches", h.createResearch)
			r.Get("/api/researches/{id}", h.getResearch)
			r.Get("/api/researches/{id}/coresearch", h.listResearchCoresearch)
			r.Get("/api/researches/{id}/coresearch/{conversation}", h.getResearchCoresearch)
			r.Patch("/api/researches/{id}", h.updateResearch)
			r.With(middleware.RequireAdmin).Delete("/api/researches/{id}", h.deleteResearch)
			r.Get("/api/agents", h.listAgents)
			r.Post("/api/agents", h.createAgent)
			r.Get("/api/agents/{id}", h.getAgent)
			r.Get("/api/agents/{id}/work", h.getAgentWork)
			r.Post("/api/agents/{id}/duplicate", h.duplicateAgent)
			r.Get("/api/agents/{id}/customize", h.getAgentCapabilities)
			r.Put("/api/agents/{id}/customize", h.saveAgentCapabilities)
			r.Patch("/api/agents/{id}", h.updateAgent)
			r.Put("/api/agents/{id}/runtime", h.bindAgentRuntime)
			r.Delete("/api/agents/{id}", h.deleteAgent)
			r.Post("/api/agents/{id}/archive", h.archiveAgent)
			r.Patch("/api/cards/{id}/properties", h.updateCardProperties)
			r.Get("/api/cards", h.listCards)
			r.Post("/api/cards", h.createCard)
			r.Post("/api/study-drafts", h.createStudyDraft)
			r.Get("/api/study-runs", h.listStudyRuns)
			r.Get("/api/study-runs/{card}/{stage}/{round}", h.studyRun)
			r.Get("/api/study-proposals", h.listStudyProposals)
			r.Put("/api/study-proposals/{id}", h.saveStudyProposal)
			r.Patch("/api/study-proposals/{id}/project", h.changeStudyProposalProject)
			r.Delete("/api/study-proposals/{id}", h.discardStudyProposal)
			r.Post("/api/study-proposals/{id}/start", h.startStudyProposal)
			r.Post("/api/packs/{id}/approve", h.approvePack)
			r.Get("/api/teams", h.listTeams)
			r.Get("/api/teams/{id}", h.getTeam)
			r.Delete("/api/teams/{id}", h.deleteTeam)
			r.Post("/api/teams/{id}/add", h.addTeam)
			r.Get("/api/cards/{id}", h.getCard)
			r.Post("/api/cards/{id}/attachments", h.attachStudyFiles)
			r.Get("/api/cards/{id}/reactions", h.studyReactions)
			r.Put("/api/cards/{id}/reactions", h.studyReactions)
			r.Delete("/api/cards/{id}/reactions", h.studyReactions)
			r.Patch("/api/cards/{id}/teams", h.setCardTeams)
			r.Patch("/api/cards/{id}/machine", h.setCardMachine)
			r.Delete("/api/cards/{id}", h.deleteCard)
			r.Get("/api/cards/{id}/comments", h.listComments)
			r.Post("/api/cards/{id}/comments", h.createComment)
			r.Delete("/api/cards/{id}/comments/{comment}", h.cancelComment)
			r.Get("/api/cards/{id}/events", h.cardEvents)
			r.Get("/api/cards/{id}/runs", h.cardRuns)
			r.Get("/api/cards/{id}/runs/{run}/reactions", h.runReactions)
			r.Put("/api/cards/{id}/runs/{run}/reactions", h.runReactions)
			r.Delete("/api/cards/{id}/runs/{run}/reactions", h.runReactions)
			r.Get("/api/cards/{id}/records", h.cardRecords)
			r.Get("/api/cards/{id}/review", h.cardReview)
			r.Get("/api/cards/{id}/report", h.cardReport)
			r.Get("/api/cards/{id}/standing", h.cardStanding)
			r.Put("/api/shares", h.putShare)
			r.Get("/api/shares", h.getShare)
			r.Delete("/api/shares", h.deleteShare)

			r.Get("/api/connectors", h.listConnectors)
			r.Get("/api/connectors/openalex", h.openAlexConnector)
			r.With(middleware.RequireOwner).Put("/api/connectors/{name}", h.setConnector)

			r.Get("/api/cards/{id}/pull-requests", h.listStudyPRs)
			r.Delete("/api/cards/{id}/pull-requests/{pr}", h.unlinkStudyPR)
			r.Get("/api/github", h.getGitHub)
			r.With(middleware.RequireOwner).Post("/api/github/connect", h.connectGitHub)
			r.With(middleware.RequireOwner).Post("/api/github/connect/existing", h.connectExistingGitHub)
			r.With(middleware.RequireOwner).Post("/api/github/connections/{installation}/retry", h.retryGitHubImport)
			r.With(middleware.RequireOwner).Patch("/api/github", h.patchGitHub)
			r.With(middleware.RequireOwner).Delete("/api/github/connections/{installation}", h.disconnectGitHub)
			r.Get("/api/slack", h.getSlack)
			r.With(middleware.RequireOwner).Put("/api/slack", h.putSlack)
			r.With(middleware.RequireOwner).Patch("/api/slack", h.patchSlack)
			r.With(middleware.RequireOwner).Delete("/api/slack", h.deleteSlack)
			r.Delete("/api/slack/binding", h.deleteSlackBinding)
			r.Post("/api/slack/link", h.postSlackLink)

			r.Get("/api/lab-chart", h.labChart)
			r.Get("/api/decisions", h.listDecisions)
			r.Get("/api/decisions/count", h.countDecisions)
			r.Post("/api/decisions/manual", h.createManualDecision)
			r.Patch("/api/decisions/{id}/manual", h.editManualDecision)
			r.Post("/api/decisions/{id}/dismiss", h.dismissManualDecision)
			r.Post("/api/decisions/{id}/read", h.readDecision)
			r.Put("/api/decisions/{id}/triage", h.triageDecision)
			r.Post("/api/decisions/{id}/keep", h.keepDecision)
			r.Post("/api/decisions/{id}/archive", h.archiveDecision)
			r.Post("/api/decisions/{id}/revive", h.reviveDecision)
			r.Post("/api/decisions/{id}/resolve", h.resolveInbox)
		})
	})
	return r
}

func (h *H) readyz(w http.ResponseWriter, r *http.Request) {
	if err := h.Store.Pool.Ping(r.Context()); err != nil {
		writeErr(w, 503, "database unavailable")
		return
	}
	if h.Limit.R != nil {
		if err := h.Limit.R.Ping(r.Context()).Err(); err != nil {
			writeErr(w, 503, "redis unavailable")
			return
		}
	}
	w.WriteHeader(204)
}
