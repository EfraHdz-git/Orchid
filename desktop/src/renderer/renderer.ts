// Dashboard window renderer
// Bridges postMessage from dashboard iframe ↔ Electron IPC

async function init(): Promise<void> {
  const port = await window.orchid.backend.getPort();
  const frame = document.getElementById('dashboard-frame') as HTMLIFrameElement;
  const loading = document.getElementById('dashboard-loading')!;

  frame.src = `http://127.0.0.1:${port}/`;

  frame.addEventListener('load', () => {
    loading.style.display = 'none';
    frame.style.display = 'block';
    sendControlledFiles();
  });

  frame.addEventListener('error', () => {
    loading.textContent = 'Could not connect to Orchid backend.';
  });

  // Map conversation files → Electron session IDs + modes (for reply routing)
  const fileToSessionId = new Map<string, string>();
  const controlledFiles: string[] = [];
  const controlledModes: Record<string, string> = {}; // file -> 'control' | 'background'

  function sendControlledFiles(): void {
    if (frame.contentWindow) {
      frame.contentWindow.postMessage(
        { type: 'orchid:controlled-files', files: controlledFiles, modes: controlledModes },
        '*'
      );
    }
  }

  // When a session gets its JSONL correlated, track the mapping
  window.orchid.session.onUpdated((session) => {
    if (session.jsonlFile) {
      fileToSessionId.set(session.jsonlFile, session.id);
      if (!controlledFiles.includes(session.jsonlFile)) {
        controlledFiles.push(session.jsonlFile);
      }
      controlledModes[session.jsonlFile] = session.mode;
      sendControlledFiles();
    }
  });

  // Bridge: iframe postMessage → Electron IPC
  window.addEventListener('message', async (event) => {
    const data = event.data;
    if (!data || !data.type) return;

    switch (data.type) {
      case 'orchid:new-session': {
        const mode = data.mode || 'control';
        const instruction = mode === 'background' ? (data.initialInstruction || '') : undefined;
        await window.orchid.session.create(data.name || 'New Session', mode, instruction);
        break;
      }
      case 'orchid:focus-session':
        window.orchid.session.focusTab(data.sessionId);
        break;
      case 'orchid:send-reply': {
        // Use claude -r to send reply to the conversation
        if (data.conversationFile && data.text) {
          console.log(`[reply] Sending via claude -r: ${data.text}`);
          const result = await window.orchid.session.reply(data.conversationFile, data.text);
          if (result.success) {
            console.log('[reply] Sent successfully');
          } else {
            console.warn('[reply] Failed:', result.error);
          }
        } else {
          console.warn('[reply] Missing conversationFile or text');
        }
        break;
      }
      case 'orchid:take-control':
        console.log('[renderer] Take control requested for:', data.agentName);
        break;
      case 'orchid:request-controlled':
        sendControlledFiles();
        break;
    }
  });
}

init();
