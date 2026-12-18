package web_test

import (
	"bytes"
	"io"
	"io/fs"
	"os/exec"
	"strings"
	"testing"

	"ackbar/web"
)

func TestGetFS(t *testing.T) {
	embeddedFS := web.GetFS()
	if embeddedFS == nil {
		t.Fatal("expected non-nil fs.FS from web.GetFS()")
	}

	requiredFiles := []string{
		"index.html",
		"style.css",
		"manifest.json",
		"app.js",
		"js/api.js",
		"js/app.js",
		"js/auth.js",
		"js/chat-activity.js",
		"js/chat-auth.js",
		"js/chat-checklist.js",
		"js/chat-commands.js",
		"js/chat-command-cards.js",
		"js/chat.js",
		"js/context-menu.js",
		"js/details.js",
		"js/fleet-update.js",
		"js/mcp-settings.js",
		"js/mermaid.js",
		"js/modals.js",
		"js/palette.js",
		"js/panel-width.js",
		"js/session-rename.js",
		"js/sse.js",
		"js/state.js",
		"js/statusbar.js",
		"js/tabs.js",
		"js/tasks.js",
		"js/tasks-dnd.js",
		"js/terminal.js",
		"js/theme.js",
		"js/transcript-cache.js",
		"js/tree.js",
		"js/utils.js",
		"icons/favicon-32.png",
		"icons/icon-192.png",
		"icons/icon-512.png",
		"icons/apple-touch-icon.png",
	}

	for _, path := range requiredFiles {
		t.Run(path, func(t *testing.T) {
			f, err := embeddedFS.Open(path)
			if err != nil {
				t.Fatalf("failed to open embedded file %s: %v", path, err)
			}
			defer f.Close()

			stat, err := f.Stat()
			if err != nil {
				t.Fatalf("failed to stat embedded file %s: %v", path, err)
			}
			if stat.IsDir() {
				t.Fatalf("expected %s to be a file, got directory", path)
			}
			if stat.Size() == 0 {
				t.Fatalf("embedded file %s is empty", path)
			}

			content, err := io.ReadAll(f)
			if err != nil {
				t.Fatalf("failed to read embedded file %s: %v", path, err)
			}
			if len(content) == 0 {
				t.Fatalf("read zero bytes from embedded file %s", path)
			}
		})
	}

	// Verify walking embedded FS
	entriesCount := 0
	err := fs.WalkDir(embeddedFS, ".", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() {
			entriesCount++
		}
		return nil
	})
	if err != nil {
		t.Fatalf("failed to walk embeddedFS: %v", err)
	}

	if entriesCount < len(requiredFiles) {
		t.Fatalf("expected at least %d files, walked %d", len(requiredFiles), entriesCount)
	}
}

func TestChatDeduplication_JS(t *testing.T) {
	embeddedFS := web.GetFS()
	f, err := embeddedFS.Open("js/chat.js")
	if err != nil {
		t.Fatalf("failed to open js/chat.js: %v", err)
	}
	defer f.Close()

	contentBytes, err := io.ReadAll(f)
	if err != nil {
		t.Fatalf("failed to read js/chat.js: %v", err)
	}
	content := string(contentBytes)

	// Verify required functions and invariants are present
	if !strings.Contains(content, "normalizePromptText") {
		t.Errorf("expected js/chat.js to contain normalizePromptText")
	}
	if !strings.Contains(content, "tabObj.inFlightPrompt") {
		t.Errorf("expected js/chat.js to track inFlightPrompt on tabObj")
	}
	if !strings.Contains(content, "dataset.inFlight") {
		t.Errorf("expected js/chat.js to mark inFlight on optimistic element")
	}
	if !strings.Contains(content, "data.status === 'queued'") {
		t.Errorf("expected js/chat.js to handle queued prompt status")
	}
	if strings.Contains(content, "fullNorm.includes(evtNorm)") {
		t.Errorf("js/chat.js must not perform broad fullNorm.includes(evtNorm) substring matching across past messages")
	}
}

func TestMultiHostAgentSetup_JS(t *testing.T) {
	embeddedFS := web.GetFS()

	// 1. Verify js/api.js multi-host functions
	fAPI, err := embeddedFS.Open("js/api.js")
	if err != nil {
		t.Fatalf("failed to open js/api.js: %v", err)
	}
	defer fAPI.Close()

	apiBytes, err := io.ReadAll(fAPI)
	if err != nil {
		t.Fatalf("failed to read js/api.js: %v", err)
	}
	apiContent := string(apiBytes)

	for _, expected := range []string{
		"function getTargetHosts()",
		"async function fetchAllAgentStatuses()",
		"async function provisionAllHosts(",
		"async function syncSkillsRepo(",
		"fetchAllAgentStatuses,",
		"provisionAllHosts",
		"syncSkillsRepo",
	} {
		if !strings.Contains(apiContent, expected) {
			t.Errorf("expected js/api.js to contain %q", expected)
		}
	}

	// 2. Verify js/tasks.js multi-host setup modal
	fTasks, err := embeddedFS.Open("js/tasks.js")
	if err != nil {
		t.Fatalf("failed to open js/tasks.js: %v", err)
	}
	defer fTasks.Close()

	tasksBytes, err := io.ReadAll(fTasks)
	if err != nil {
		t.Fatalf("failed to read js/tasks.js: %v", err)
	}
	tasksContent := string(tasksBytes)

	for _, expected := range []string{
		"fetchAllAgentStatuses",
		"provisionAllHosts",
		"syncSkillsRepo",
		"mAgentHostTabs",
		"renderHostSections",
		"renderSkillsRepoCard",
		"btn-configure-single-host",
		"btn-sync-skills-repo",
		"btn-clone-skills-repo",
	} {
		if !strings.Contains(tasksContent, expected) {
			t.Errorf("expected js/tasks.js to contain %q", expected)
		}
	}
}

func TestTabDeduplicationAndSafeMigration_JS(t *testing.T) {
	embeddedFS := web.GetFS()
	f, err := embeddedFS.Open("js/tabs.js")
	if err != nil {
		t.Fatalf("failed to open js/tabs.js: %v", err)
	}
	defer f.Close()

	contentBytes, err := io.ReadAll(f)
	if err != nil {
		t.Fatalf("failed to read js/tabs.js: %v", err)
	}
	content := string(contentBytes)

	for _, expected := range []string{
		"function isSameUnderlyingSession(",
		"function destroyTabResources(",
		"existingNewTab && existingNewTab !== tab",
		"destroyTabResources(existingNewTab)",
		"isSameUnderlyingSession(session, existingTab.session)",
	} {
		if !strings.Contains(content, expected) {
			t.Errorf("expected js/tabs.js to contain %q", expected)
		}
	}
}

func TestHeadlessThinkingBubblePersistence_JS(t *testing.T) {
	embeddedFS := web.GetFS()

	fChat, err := embeddedFS.Open("js/chat.js")
	if err != nil {
		t.Fatalf("failed to open js/chat.js: %v", err)
	}
	defer fChat.Close()

	chatBytes, err := io.ReadAll(fChat)
	if err != nil {
		t.Fatalf("failed to read js/chat.js: %v", err)
	}
	chatContent := string(chatBytes)

	for _, expected := range []string{
		"const hasLiveTurnMsg = Boolean(tabObj.activeTurnMsgEl && tabObj.activeTurnMsgEl.isConnected);",
		"const hasLiveActivity = Boolean(tabObj.activeInStreamActivityEl && tabObj.activeInStreamActivityEl.isConnected);",
		"if (!hasLiveTurnMsg && !hasLiveActivity) {",
		"tabObj.session.state = 1;",
		"if (match) match.state = 1;",
		"tabObj.session.state = 3;",
		"if (match && isSessionWorking(match)) match.state = 3;",
		"tabObj.dispatchingPrompt = true;",
		"tabObj.dispatchingPrompt = false;",
		"if (!working && activeTurnUI && !tabObj.dispatchingPrompt) {",
		"} else if (working) {",
		"tabObj._lastTranscriptLoadAt = Date.now();",
		"if (!liveTurnMsgEl && !liveActivityEl && (tabObj.sending || isSessionWorking(tabObj.session))) {",
		"} else if (!liveTurnMsgEl && (tabObj.sending || isSessionWorking(tabObj.session))) {",
		"pauseInStreamActivity,",
		"deduplicateInStreamActivities,",
	} {
		if !strings.Contains(chatContent, expected) {
			t.Errorf("expected js/chat.js to contain %q", expected)
		}
	}

	fTabs, err := embeddedFS.Open("js/tabs.js")
	if err != nil {
		t.Fatalf("failed to open js/tabs.js: %v", err)
	}
	defer fTabs.Close()

	tabsBytes, err := io.ReadAll(fTabs)
	if err != nil {
		t.Fatalf("failed to read js/tabs.js: %v", err)
	}
	tabsContent := string(tabsBytes)

	for _, expected := range []string{
		"setChatSending,",
		"isSessionWorking,",
		"if (isSessionWorking(currentSess) || (tab.sending && !currentSess)) {",
		"setChatSending(tab, true);",
		"if ((tab._transcriptReqId || 0) === prevReqId && (Date.now() - (tab._lastTranscriptLoadAt || 0)) > 200) {",
		"loadChatTranscript(tab);",
	} {
		if !strings.Contains(tabsContent, expected) {
			t.Errorf("expected js/tabs.js to contain %q", expected)
		}
	}
}

func TestHeadlessChatDictationAndPasteFocus_JS(t *testing.T) {
	embeddedFS := web.GetFS()

	fChat, err := embeddedFS.Open("js/chat.js")
	if err != nil {
		t.Fatalf("failed to open js/chat.js: %v", err)
	}
	defer fChat.Close()

	chatBytes, err := io.ReadAll(fChat)
	if err != nil {
		t.Fatalf("failed to read js/chat.js: %v", err)
	}
	chatContent := string(chatBytes)

	for _, expected := range []string{
		"function insertTextIntoPromptInput(",
		"function extractPastedAttachmentFiles(",
		"document.addEventListener('paste'",
		"insertTextIntoPromptInput(activeTab.chatInputEl, pastedText)",
		"insertTextIntoPromptInput(tabObj.chatInputEl, pastedText)",
		"e._ackbarPasteHandled = true;",
		"navigator.clipboard.readText()",
		"tabObj.chatComposerBox.addEventListener('click'",
		"chatViewEl.addEventListener('click'",
		"insertTextIntoPromptInput,",
	} {
		if !strings.Contains(chatContent, expected) {
			t.Errorf("expected js/chat.js to contain %q", expected)
		}
	}

	if strings.Contains(chatContent, "if (document.activeElement === activeTab.chatInputEl) return;") {
		t.Errorf("js/chat.js must not skip document paste handling when activeElement is chatInputEl")
	}

	fTabs, err := embeddedFS.Open("js/tabs.js")
	if err != nil {
		t.Fatalf("failed to open js/tabs.js: %v", err)
	}
	defer fTabs.Close()

	tabsBytes, err := io.ReadAll(fTabs)
	if err != nil {
		t.Fatalf("failed to read js/tabs.js: %v", err)
	}
	tabsContent := string(tabsBytes)

	for _, expected := range []string{
		"function isAuxiliaryInputFocused(",
		"function isHeadlessSession(",
		"function teardownChatInTab(",
		"function mountChatInTab(",
		"function teardownTerminalInTab(",
		"function mountTerminalInTab(",
		"async function handleSwitchHeadless(",
		"/v1/sessions/switch-headless",
		"workBoardView",
		"if (!isAuxiliaryInputFocused(tab.chatInputEl))",
		"document.activeElement !== tab.chatInputEl",
		"isAuxiliaryInputFocused,",
		"handleSwitchHeadless,",
	} {
		if !strings.Contains(tabsContent, expected) {
			t.Errorf("expected js/tabs.js to contain %q", expected)
		}
	}
}

func TestInspectorRightPane_JS(t *testing.T) {
	embeddedFS := web.GetFS()

	checkFileContains := func(path string, expectedList []string) {
		t.Helper()
		f, err := embeddedFS.Open(path)
		if err != nil {
			t.Fatalf("failed to open %s: %v", path, err)
		}
		defer f.Close()
		b, err := io.ReadAll(f)
		if err != nil {
			t.Fatalf("failed to read %s: %v", path, err)
		}
		content := string(b)
		for _, expected := range expectedList {
			if !strings.Contains(content, expected) {
				t.Errorf("expected %s to contain %q", path, expected)
			}
		}
	}

	checkFileContains("index.html", []string{
		`id="inspectorResizer"`,
		`id="inspectorPanel"`,
		`id="inspectorHeaderLeft"`,
		`id="inspectorTitle"`,
		`id="inspectorActions"`,
		`id="btnCloseInspector"`,
		`id="inspectorBody"`,
	})

	checkFileContains("style.css", []string{
		".inspector-panel",
		".inspector-header",
		".inspector-title",
		".inspector-subtitle",
		".inspector-close-btn",
		".inspector-body",
	})

	checkFileContains("js/state.js", []string{
		"inspectorState: null",
		"inspectorResizer: document.getElementById('inspectorResizer')",
		"inspectorPanel: document.getElementById('inspectorPanel')",
		"btnCloseInspector: document.getElementById('btnCloseInspector')",
		"inspectorBody: document.getElementById('inspectorBody')",
	})

	checkFileContains("js/details.js", []string{
		"let inspectorRequestSeq = 0;",
		"if (reqSeq !== inspectorRequestSeq) return;",
		"function refitActiveTerminal()",
		"function openInspectorPane(",
		"function closeInspectorPane()",
		"ackbar_inspector_width",
		"openInspectorPane,",
		"closeInspectorPane,",
	})

	checkFileContains("js/tabs.js", []string{
		"closeInspectorPane",
		"state.inspectorState.type === 'details'",
	})

	checkFileContains("js/app.js", []string{
		"closeInspectorPane",
		"ackbar_inspector_width",
		"isResizingInspector",
	})
}

func TestSupervisorSidebarAndTreeSections_JS(t *testing.T) {
	embeddedFS := web.GetFS()

	checkFileContains := func(path string, expectedList []string) {
		t.Helper()
		f, err := embeddedFS.Open(path)
		if err != nil {
			t.Fatalf("failed to open %s: %v", path, err)
		}
		defer f.Close()
		b, err := io.ReadAll(f)
		if err != nil {
			t.Fatalf("failed to read %s: %v", path, err)
		}
		content := string(b)
		for _, expected := range expectedList {
			if !strings.Contains(content, expected) {
				t.Errorf("expected %s to contain %q", path, expected)
			}
		}
	}

	checkFileContains("index.html", []string{
		`id="sidebarSwitcherBar"`,
		`id="btnSidebarModeAll"`,
		`id="btnSidebarModeSupervisors"`,
		`id="btnNewSupervisor"`,
		`id="btnNewSupervisorAgy"`,
		`🌐 All Tree`,
		`⚓ Supervisors`,
		`+ ⚓ Claude`,
		`+ ⚓ AGY`,
	})

	checkFileContains("js/tree.js", []string{
		"function renderActiveSubsection(",
		"function appendCategorizedActiveSessions(",
		"'⚓ Supervisors'",
		"'📋 Tasks'",
		"'💻 Manual Sessions'",
		"state.sidebarViewMode === 'supervisors'",
	})

	checkFileContains("js/api.js", []string{
		"async function spawnZeroInputSupervisor(",
		"is_supervisor: true",
		"existing.is_supervisor = true",
		"existing.current_task_id = sess.current_task_id",
	})
}

func TestPhase3_TasksAndArtifacts_JS(t *testing.T) {
	embeddedFS := web.GetFS()

	checkFileContains := func(path string, expectedList []string) {
		t.Helper()
		f, err := embeddedFS.Open(path)
		if err != nil {
			t.Fatalf("failed to open %s: %v", path, err)
		}
		defer f.Close()
		b, err := io.ReadAll(f)
		if err != nil {
			t.Fatalf("failed to read %s: %v", path, err)
		}
		content := string(b)
		for _, expected := range expectedList {
			if !strings.Contains(content, expected) {
				t.Errorf("expected %s to contain %q", path, expected)
			}
		}
	}

	checkFileContains("js/tasks.js", []string{
		"task-kind-badge",
		"task-node-badge",
		"task-workstreams-bar",
		"task-workstream-pill",
		"btn-approve-plan",
		"btn-nudge-task",
		"btn-view-deliverable-md",
		"showDeliverableContentModal",
		"mTaskKind",
		"mEditKind",
		"sendSessionRespondSafe",
		"/v1/sessions/respond",
		"cleanStatus",
		"Open External Link",
		"activeWorker",
		"state.tasks = boardTasks",
	})

	checkFileContains("js/tree.js", []string{
		"badge-task",
		"task_kind === 'design'",
	})

	checkFileContains("style.css", []string{
		".task-kind-badge",
		".task-node-badge",
		".task-workstreams-bar",
		".task-workstream-pill",
	})
}

func TestJSSyntaxValidity(t *testing.T) {
	nodePath, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node binary not found in PATH; skipping JS syntax validation")
	}

	embeddedFS := web.GetFS()
	entries, err := fs.ReadDir(embeddedFS, "js")
	if err != nil {
		t.Fatalf("failed to read js dir from embeddedFS: %v", err)
	}

	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".js") {
			continue
		}
		path := "js/" + entry.Name()
		t.Run(path, func(t *testing.T) {
			f, err := embeddedFS.Open(path)
			if err != nil {
				t.Fatalf("failed to open %s: %v", path, err)
			}
			defer f.Close()

			content, err := io.ReadAll(f)
			if err != nil {
				t.Fatalf("failed to read %s: %v", path, err)
			}

			cmd := exec.Command(nodePath, "--input-type=module", "--check")
			cmd.Stdin = bytes.NewReader(content)
			out, err := cmd.CombinedOutput()
			if err != nil {
				t.Fatalf("JS syntax check failed for %s: %v\nOutput:\n%s", path, err, string(out))
			}
		})
	}
}

func TestPhase4_VoiceCompanion_JS(t *testing.T) {
	embeddedFS := web.GetFS()

	checkFileContains := func(path string, expectedList []string) {
		t.Helper()
		f, err := embeddedFS.Open(path)
		if err != nil {
			t.Fatalf("failed to open %s: %v", path, err)
		}
		defer f.Close()
		b, err := io.ReadAll(f)
		if err != nil {
			t.Fatalf("failed to read %s: %v", path, err)
		}
		content := string(b)
		for _, expected := range expectedList {
			if !strings.Contains(content, expected) {
				t.Errorf("expected %s to contain %q", path, expected)
			}
		}
	}

	checkFileContains("style.css", []string{
		".btn-chat-autoread",
		".btn-chat-mic",
		".btn-read-chat-msg",
		".btn-stop-chat-msg",
		".btn-replay-chat-msg",
		".btn-full-read-chat-msg",
		".chat-msg.speaking",
		".chat-suggested-chips",
		".chat-suggested-chip",
	})

	checkFileContains("js/chat.js", []string{
		"sanitizeMarkdownForSpeech",
		"isSimpleSpeechCandidate",
		"resolveLiveMessageEl",
		"stopActiveSpeech",
		"speakText",
		"handleReadChatMessage",
		"handleReplayChatMessage",
		"toggleVoiceMic",
		"renderSuggestedChips",
		"isChatAutoReadEnabled",
		"/v1/sessions/summarize-speech",
		"speechSynthesis",
		"SpeechRecognition",
	})
}

func TestMermaidFlowcharts_JS(t *testing.T) {
	embeddedFS := web.GetFS()

	checkFileContains := func(path string, expectedList []string) {
		t.Helper()
		f, err := embeddedFS.Open(path)
		if err != nil {
			t.Fatalf("failed to open %s: %v", path, err)
		}
		defer f.Close()
		b, err := io.ReadAll(f)
		if err != nil {
			t.Fatalf("failed to read %s: %v", path, err)
		}
		content := string(b)
		for _, expected := range expectedList {
			if !strings.Contains(content, expected) {
				t.Errorf("expected %s to contain %q", path, expected)
			}
		}
	}

	checkFileContains("index.html", []string{
		"mermaid.min.js",
	})

	checkFileContains("js/mermaid.js", []string{
		"renderMermaidDiagrams",
		"normalizeMermaidForRender",
		"isMermaidSource",
		"mermaid-diagram-block",
		"btn-copy-mermaid",
		"btn-mermaid-toggle",
	})

	checkFileContains("js/chat.js", []string{
		"renderMermaidDiagrams",
	})

	checkFileContains("style.css", []string{
		".mermaid-diagram-block",
		".mermaid-toolbar",
		".btn-mermaid-toggle",
		".btn-copy-mermaid",
	})
}

func TestWebChatDraftPersistence(t *testing.T) {
	embeddedFS := web.GetFS()

	checkFileContains := func(path string, expectedList []string) {
		t.Helper()
		f, err := embeddedFS.Open(path)
		if err != nil {
			t.Fatalf("failed to open %s: %v", path, err)
		}
		defer f.Close()
		b, err := io.ReadAll(f)
		if err != nil {
			t.Fatalf("failed to read %s: %v", path, err)
		}
		content := string(b)
		for _, expected := range expectedList {
			if !strings.Contains(content, expected) {
				t.Errorf("expected %s to contain %q", path, expected)
			}
		}
	}

	checkFileContains("js/state.js", []string{
		"chatDrafts",
		"ackbar_chat_drafts",
		"saveChatDraft",
		"getChatDraft",
		"clearChatDraft",
		"migrateChatDraft",
	})

	checkFileContains("js/tabs.js", []string{
		"saveChatDraft",
		"migrateChatDraft",
	})

	checkFileContains("js/chat.js", []string{
		"getChatDraft",
		"saveChatDraft",
		"clearChatDraft",
	})

	checkFileContains("js/terminal.js", []string{
		"saveChatDraft",
	})
}

func TestMarkdownTableResponsiveCSS(t *testing.T) {
	embeddedFS := web.GetFS()
	f, err := embeddedFS.Open("style.css")
	if err != nil {
		t.Fatalf("failed to open style.css: %v", err)
	}
	defer f.Close()

	b, err := io.ReadAll(f)
	if err != nil {
		t.Fatalf("failed to read style.css: %v", err)
	}
	css := string(b)

	expectedRules := []string{
		"min-width: 8ch",
		"word-break: normal",
		"overflow-wrap: break-word",
	}
	for _, rule := range expectedRules {
		if !strings.Contains(css, rule) {
			t.Errorf("expected style.css to contain %q", rule)
		}
	}

	disallowedRules := []string{
		"max-width: 850px",
	}
	for _, rule := range disallowedRules {
		if strings.Contains(css, rule) {
			t.Errorf("expected style.css not to contain %q", rule)
		}
	}
}

func TestWorkBoardKanbanDragAndDrop_Integration(t *testing.T) {
	embeddedFS := web.GetFS()

	fDnd, err := embeddedFS.Open("js/tasks-dnd.js")
	if err != nil {
		t.Fatalf("failed to open embedded js/tasks-dnd.js: %v", err)
	}
	defer fDnd.Close()
	dndBytes, err := io.ReadAll(fDnd)
	if err != nil {
		t.Fatalf("failed to read js/tasks-dnd.js: %v", err)
	}
	dndContent := string(dndBytes)
	for _, expectedExport := range []string{
		"VALID_TASK_STATUSES",
		"computeStatusTransitionPatch",
		"initKanbanDragAndDrop",
		"isTaskDragging",
		"isInteractiveCardElement",
	} {
		if !strings.Contains(dndContent, expectedExport) {
			t.Errorf("expected js/tasks-dnd.js to export %q", expectedExport)
		}
	}

	fIndex, err := embeddedFS.Open("index.html")
	if err != nil {
		t.Fatalf("failed to open embedded index.html: %v", err)
	}
	defer fIndex.Close()
	indexBytes, err := io.ReadAll(fIndex)
	if err != nil {
		t.Fatalf("failed to read index.html: %v", err)
	}
	indexContent := string(indexBytes)
	for _, expectedStatusAttr := range []string{
		`id="colNew" data-status="NEW"`,
		`id="colInProgress" data-status="IN_PROGRESS"`,
		`id="colReview" data-status="REVIEW"`,
		`id="colDone" data-status="DONE"`,
	} {
		if !strings.Contains(indexContent, expectedStatusAttr) {
			t.Errorf("expected index.html to contain %q", expectedStatusAttr)
		}
	}

	fTasks, err := embeddedFS.Open("js/tasks.js")
	if err != nil {
		t.Fatalf("failed to open embedded js/tasks.js: %v", err)
	}
	defer fTasks.Close()
	tasksBytes, err := io.ReadAll(fTasks)
	if err != nil {
		t.Fatalf("failed to read js/tasks.js: %v", err)
	}
	tasksContent := string(tasksBytes)
	for _, expectedWiring := range []string{
		`draggable="true"`,
		`initKanbanDragAndDrop`,
		`computeStatusTransitionPatch`,
		`isTaskDragging`,
	} {
		if !strings.Contains(tasksContent, expectedWiring) {
			t.Errorf("expected js/tasks.js to contain %q", expectedWiring)
		}
	}
}

func TestHeadlessChatNativeUX_Web(t *testing.T) {
	embeddedFS := web.GetFS()

	readEmbedded := func(path string) string {
		t.Helper()
		f, err := embeddedFS.Open(path)
		if err != nil {
			t.Fatalf("failed to open %s: %v", path, err)
		}
		defer f.Close()
		b, err := io.ReadAll(f)
		if err != nil {
			t.Fatalf("failed to read %s: %v", path, err)
		}
		return string(b)
	}

	chatJS := readEmbedded("js/chat.js")
	for _, expected := range []string{
		"function replacePromptInputRange(",
		"function handlePromptInputUndoKeydown(",
		"function resetPromptInputUndoHistory(",
		"function isChatNearBottom(",
		"function scrollChatToBottom(",
		"btn-chat-scroll-bottom",
		"chat-composer-toolbar",
		"chat-code-header",
		"chat-code-lang",
		"e.target.closest('button, input, a, .chat-pill')",
	} {
		if !strings.Contains(chatJS, expected) {
			t.Errorf("expected js/chat.js to contain %q", expected)
		}
	}
	for _, disallowed := range []string{
		"chat-msg-header",
		"chat-msg-role",
	} {
		if strings.Contains(chatJS, disallowed) {
			t.Errorf("expected js/chat.js not to contain %q", disallowed)
		}
	}

	utilsJS := readEmbedded("js/utils.js")
	if !strings.Contains(utilsJS, "markdown-table-wrap") {
		t.Errorf("expected js/utils.js to contain %q", "markdown-table-wrap")
	}

	styleCSS := readEmbedded("style.css")
	for _, expected := range []string{
		"padding-inline: max(20px, calc((100% - var(--chat-max-width)) / 2))",
		"--chat-max-width: 46rem;",
		"--chat-max-width: 54rem;",
		`:root[data-chat-width="medium"]`,
		`:root[data-chat-width="wide"]`,
		`:root[data-chat-width="fill"]`,
		".settings-layout",
		".settings-nav",
		".theme-preset-grid",
		".theme-preset-card",
		".markdown-table-wrap",
		".chat-code-header",
		".btn-chat-scroll-bottom",
		".chat-composer-toolbar",
		".transcript-msg:hover .btn-copy-chat-msg",
	} {
		if !strings.Contains(styleCSS, expected) {
			t.Errorf("expected style.css to contain %q", expected)
		}
	}
}

func TestSidebarWidthPersistence_Web(t *testing.T) {
	embeddedFS := web.GetFS()

	checkFileContains := func(path string, expectedList []string) {
		t.Helper()
		f, err := embeddedFS.Open(path)
		if err != nil {
			t.Fatalf("failed to open %s: %v", path, err)
		}
		defer f.Close()
		b, err := io.ReadAll(f)
		if err != nil {
			t.Fatalf("failed to read %s: %v", path, err)
		}
		content := string(b)
		for _, expected := range expectedList {
			if !strings.Contains(content, expected) {
				t.Errorf("expected %s to contain %q", path, expected)
			}
		}
	}

	checkFileContains("index.html", []string{
		"ackbar_sidebar_width",
		"--sidebar-width",
	})

	checkFileContains("style.css", []string{
		"width: var(--sidebar-width, 320px);",
		"min-width: 220px;",
		"max-width: 600px;",
	})

	checkFileContains("js/panel-width.js", []string{
		"SIDEBAR_WIDTH_STORAGE_KEY = 'ackbar_sidebar_width'",
		"export function clampSidebarWidth(",
		"export function loadStoredSidebarWidth(",
		"export function saveStoredSidebarWidth(",
		"export function restoreSidebarWidth(",
	})

	checkFileContains("js/app.js", []string{
		"from './panel-width.js'",
		"restoreSidebarWidth(el.sidebarPanel)",
		"clampSidebarWidth(",
		"saveStoredSidebarWidth(",
		"--sidebar-width",
	})
}

func TestSessionHistorySpeedup_Web(t *testing.T) {
	embeddedFS := web.GetFS()

	readEmbedded := func(path string) string {
		t.Helper()
		f, err := embeddedFS.Open(path)
		if err != nil {
			t.Fatalf("failed to open %s: %v", path, err)
		}
		defer f.Close()
		b, err := io.ReadAll(f)
		if err != nil {
			t.Fatalf("failed to read %s: %v", path, err)
		}
		return string(b)
	}

	styleCSS := readEmbedded("style.css")
	for _, expected := range []string{
		".chat-messages-container:not(.is-loading):empty::before",
		".chat-history-loading",
		".chat-history-loading-spinner",
		".chat-history-loading-label",
	} {
		if !strings.Contains(styleCSS, expected) {
			t.Errorf("expected style.css to contain %q", expected)
		}
	}

	chatJS := readEmbedded("js/chat.js")
	for _, expected := range []string{
		"from './transcript-cache.js'",
		"showTranscriptLoadingState",
		"clearTranscriptLoadingState",
		"fetchOlderTranscriptPage",
		"include_subagents=false",
	} {
		if !strings.Contains(chatJS, expected) {
			t.Errorf("expected js/chat.js to contain %q", expected)
		}
	}
}

func TestSessionRenameContextMenu_Web(t *testing.T) {
	embeddedFS := web.GetFS()

	for _, path := range []string{"index.html", "js/state.js", "js/app.js"} {
		f, err := embeddedFS.Open(path)
		if err != nil {
			t.Fatalf("failed to open %s: %v", path, err)
		}
		b, err := io.ReadAll(f)
		f.Close()
		if err != nil {
			t.Fatalf("failed to read %s: %v", path, err)
		}
		if !strings.Contains(string(b), "cmItemRename") {
			t.Errorf("expected %s to contain %q", path, "cmItemRename")
		}
	}
}
