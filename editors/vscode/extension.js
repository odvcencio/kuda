'use strict';

const v = require('vscode');
const { spawn, execFile } = require('child_process');

const selector = ['kuda', 'kdm'].map(language => ({ language, scheme: 'file' }));
const config = () => v.workspace.getConfiguration('kuda');
const trusted = () => v.workspace.isTrusted && config().get('workspace.trusted', false);
function hints() {
  const settings = config();
  const enabled = settings.get('inlayHints.enable', true);
  return Object.fromEntries(['types', 'parameters', 'sizes', 'uses', 'allocFacts']
    .map(key => [key, enabled && settings.get('inlayHints.' + key, true)]));
}

function connect(command, args, cwd, output, diagnostics) {
  const child = spawn(command, args, { cwd, stdio: 'pipe' });
  const pending = new Map();
  let serial = 0;
  let bytes = Buffer.alloc(0);
  let stopped = false;
  let closing;

  function stop(error) {
    if (stopped) return;
    stopped = true;
    if (!closing) output.appendLine(error.message);
    for (const entry of pending.values()) entry.reject(error);
    pending.clear();
    if (!closing) diagnostics.clear();
    if (child.exitCode === null && !child.signalCode) child.kill();
  }

  function send(message) {
    if (stopped) return;
    const body = JSON.stringify({ jsonrpc: '2.0', ...message });
    child.stdin.write('Content-Length: ' + Buffer.byteLength(body) + '\r\n\r\n' + body);
  }

  function request(method, params) {
    if (stopped || closing) return Promise.reject(new Error('Kuda server stopped'));
    const id = ++serial;
    return new Promise((resolve, reject) => {
      pending.set(id, { resolve, reject });
      send({ id, method, params });
    });
  }

  function receive({ method, params, id, result, error }) {
    if (method === 'textDocument/publishDiagnostics') {
      diagnostics.set(v.Uri.parse(params.uri), (params.diagnostics || []).map(d => {
        const item = new v.Diagnostic(range(d.range), d.message, (d.severity || 1) - 1);
        item.source = d.source || 'kuda';
        item.code = d.codeDescription ? { value: d.code, target: v.Uri.parse(d.codeDescription.href) } : d.code;
        return item;
      }));
      return;
    }
    const entry = pending.get(id);
    if (!entry) return;
    pending.delete(id);
    if (error) entry.reject(new Error(error.message));
    else entry.resolve(result);
  }

  child.on('error', stop);
  child.stdin.on('error', stop);
  child.stdout.on('error', stop);
  child.stderr.on('error', stop);
  child.stderr.setEncoding('utf8').on('data', chunk => output.append(chunk));
  child.on('exit', (code, signal) => stop(new Error('Kuda server exited (' + (signal || code) + ')')));
  child.stdout.on('data', chunk => {
    bytes = Buffer.concat([bytes, chunk]);
    try {
      while (!stopped) {
        const end = bytes.indexOf('\r\n\r\n');
        if (end < 0) return;
        const header = bytes.toString('ascii', 0, end);
        const length = Number(/^Content-Length:\s*(\d+)\s*$/im.exec(header)?.[1]);
        if (!Number.isSafeInteger(length)) throw new Error('Invalid Kuda response length');
        const next = end + 4 + length;
        if (bytes.length < next) return;
        const message = JSON.parse(bytes.toString('utf8', end + 4, next));
        bytes = bytes.subarray(next);
        receive(message);
      }
    } catch (error) {
      stop(error);
    }
  });

  async function shutdown() {
    if (stopped) return;
    const timer = setTimeout(() => stop(new Error('Kuda shutdown timed out')), 2000);
    try {
      await request('shutdown', null);
      send({ method: 'exit' });
      child.stdin.end();
    } catch (error) {
      stop(error);
    } finally {
      if (stopped) clearTimeout(timer);
      else child.once('exit', () => clearTimeout(timer));
    }
  }
  return {
    request,
    notify(method, params) { if (!closing) send({ method, params }); },
    dispose() { return closing ||= shutdown(); }
  };
}

const pos = p => new v.Position(p.line, p.character);
const range = r => new v.Range(pos(r.start), pos(r.end));
const wireRange = r => ({ start: r.start, end: r.end });
const location = l => new v.Location(v.Uri.parse(l.uri), range(l.range));
const edits = list => (list || []).map(e => v.TextEdit.replace(range(e.range), e.newText));
function workspaceEdit(edit) {
  const result = new v.WorkspaceEdit();
  for (const [uri, changes] of Object.entries(edit.changes || {})) {
    result.set(v.Uri.parse(uri), edits(changes));
  }
  return result;
}

function symbol(s) {
  const item = new v.DocumentSymbol(s.name, s.detail || '', s.kind - 1, range(s.range), range(s.selectionRange));
  item.children = (s.children || []).map(symbol);
  return item;
}

function selection(s) {
  return new v.SelectionRange(range(s.range), s.parent && selection(s.parent));
}

function hierarchyItem(Type, item) {
  const node = new Type(item.kind - 1, item.name, item.detail || '', v.Uri.parse(item.uri),
    range(item.range), range(item.selectionRange));
  node.original = item;
  return node;
}

function tokens(result) {
  if (result.edits) {
    return new v.SemanticTokensEdits(result.edits.map(e => new v.SemanticTokensEdit(
      e.start, e.deleteCount, e.data ? Uint32Array.from(e.data) : undefined)), result.resultId);
  }
  return new v.SemanticTokens(Uint32Array.from(result.data || []), result.resultId);
}

const doc = d => ({ uri: d.uri.toString() });
// The self-hosted kuda announces fewer capabilities than the Go-based one.
// Register a provider only for a method that the server supports.
function registerProviders(add, request, caps, refresh) {
  const l = v.languages;
  const query = (name, d, params = {}) =>
    request('textDocument/' + name, { textDocument: doc(d), ...params });
  const at = (name, d, position) => query(name, d, { position });
  const list = async promise => (await promise) || [];

  if (caps.hoverProvider) add(l.registerHoverProvider(selector, {
    async provideHover(d, p) {
      const h = await at('hover', d, p);
      return h && new v.Hover(new v.MarkdownString(h.contents.value), h.range && range(h.range));
    }
  }));
  if (caps.completionProvider) add(l.registerCompletionItemProvider(selector, {
    async provideCompletionItems(d, p) {
      const result = await at('completion', d, p);
      // VS Code orders completion kinds differently from LSP.
      const kinds = ['Text', 'Method', 'Function', 'Constructor', 'Field', 'Variable', 'Class',
        'Interface', 'Module', 'Property', 'Unit', 'Value', 'Enum', 'Keyword', 'Snippet',
        'Color', 'File', 'Reference', 'Folder', 'EnumMember', 'Constant', 'Struct', 'Event',
        'Operator', 'TypeParameter'];
      return new v.CompletionList((result.items || []).map(i =>
        Object.assign(new v.CompletionItem(i.label, v.CompletionItemKind[kinds[i.kind - 1]]),
          { detail: i.detail, documentation: i.documentation, insertText: i.insertText })), result.isIncomplete);
    }
  }, ...caps.completionProvider.triggerCharacters));
  if (caps.definitionProvider) add(l.registerDefinitionProvider(selector, {
    async provideDefinition(d, p) {
      const result = await at('definition', d, p);
      return result && location(result);
    }
  }));
  if (caps.typeDefinitionProvider) add(l.registerTypeDefinitionProvider(selector, {
    async provideTypeDefinition(d, p) { return (await list(at('typeDefinition', d, p))).map(location); }
  }));
  if (caps.implementationProvider) add(l.registerImplementationProvider(selector, {
    async provideImplementation(d, p) { return (await list(at('implementation', d, p))).map(location); }
  }));
  if (caps.referencesProvider) add(l.registerReferenceProvider(selector, {
    async provideReferences(d, position, context) {
      return (await list(query('references', d, { position, context }))).map(location);
    }
  }));
  if (caps.renameProvider) add(l.registerRenameProvider(selector, {
    async prepareRename(d, p) {
      const r = await at('prepareRename', d, p);
      if (!r) throw new Error('There is no name here that can change.');
      return { range: range(r.range), placeholder: r.placeholder };
    },
    async provideRenameEdits(d, position, newName) {
      return workspaceEdit(await query('rename', d, { position, newName }));
    }
  }));
  if (caps.documentSymbolProvider) add(l.registerDocumentSymbolProvider(selector, {
    async provideDocumentSymbols(d) { return (await list(query('documentSymbol', d))).map(symbol); }
  }));
  if (caps.workspaceSymbolProvider) add(l.registerWorkspaceSymbolProvider({
    async provideWorkspaceSymbols(query) {
      return (await list(request('workspace/symbol', { query }))).map(s =>
        new v.SymbolInformation(s.name, s.kind - 1, s.containerName || '', location(s.location)));
    }
  }));
  if (caps.codeActionProvider) add(l.registerCodeActionsProvider(selector, {
    async provideCodeActions(d, r, context) {
      const diagnostics = context.diagnostics.filter(x => x.source?.startsWith('kuda')).map(x => ({
        range: wireRange(x.range), message: x.message, code: x.code?.value ?? x.code
      }));
      const actions = await list(query('codeAction', d, { range: wireRange(r), context: { diagnostics } }));
      return actions.map(a => {
        const action = new v.CodeAction(a.title, v.CodeActionKind.Empty.append(a.kind));
        if (a.edit) action.edit = workspaceEdit(a.edit);
        action.isPreferred = a.isPreferred;
        return action;
      });
    }
  }));
  if (caps.documentFormattingProvider) add(l.registerDocumentFormattingEditProvider(selector, {
    async provideDocumentFormattingEdits(d, options) { return edits(await query('formatting', d, { options })); }
  }));
  if (caps.signatureHelpProvider) add(l.registerSignatureHelpProvider(selector, {
    async provideSignatureHelp(d, p) {
      const h = await at('signatureHelp', d, p);
      if (!h) return;
      const help = new v.SignatureHelp();
      help.activeParameter = h.activeParameter;
      help.activeSignature = h.activeSignature;
      help.signatures = (h.signatures || []).map(s => {
        const info = new v.SignatureInformation(s.label, s.documentation && new v.MarkdownString(s.documentation.value));
        info.parameters = (s.parameters || []).map(p => new v.ParameterInformation(p.label));
        return info;
      });
      return help;
    }
  }, ...caps.signatureHelpProvider.triggerCharacters));
  if (caps.inlayHintProvider) add(l.registerInlayHintsProvider(selector, {
    onDidChangeInlayHints: refresh.event,
    async provideInlayHints(d, r) {
      return (await list(query('inlayHint', d, { range: wireRange(r) }))).map(h =>
        Object.assign(new v.InlayHint(pos(h.position), h.label, h.kind),
          { paddingLeft: h.paddingLeft, paddingRight: h.paddingRight }));
    }
  }));
  if (caps.semanticTokensProvider) {
    const { legend, full } = caps.semanticTokensProvider;
    const fullTokens = async d => tokens(await query('semanticTokens/full', d));
    add(l.registerDocumentSemanticTokensProvider(selector, {
      provideDocumentSemanticTokens: fullTokens,
      async provideDocumentSemanticTokensEdits(d, previousResultId) {
        if (!full.delta || !previousResultId) return fullTokens(d);
        return tokens(await query('semanticTokens/full/delta', d, { previousResultId }));
      }
    }, new v.SemanticTokensLegend(legend.tokenTypes, legend.tokenModifiers)));
  }

  const call = item => hierarchyItem(v.CallHierarchyItem, item);
  const type = item => hierarchyItem(v.TypeHierarchyItem, item);
  const related = (method, node) => list(request(method, { item: node.original }));
  if (caps.callHierarchyProvider) add(l.registerCallHierarchyProvider(selector, {
    async prepareCallHierarchy(d, p) { return (await list(at('prepareCallHierarchy', d, p))).map(call); },
    async provideCallHierarchyIncomingCalls(node) {
      return (await related('callHierarchy/incomingCalls', node)).map(c =>
        new v.CallHierarchyIncomingCall(call(c.from), c.fromRanges.map(range)));
    },
    async provideCallHierarchyOutgoingCalls(node) {
      return (await related('callHierarchy/outgoingCalls', node)).map(c =>
        new v.CallHierarchyOutgoingCall(call(c.to), c.fromRanges.map(range)));
    }
  }));
  if (caps.typeHierarchyProvider) add(l.registerTypeHierarchyProvider(selector, {
    async prepareTypeHierarchy(d, p) { return (await list(at('prepareTypeHierarchy', d, p))).map(type); },
    async provideTypeHierarchySupertypes(node) { return (await related('typeHierarchy/supertypes', node)).map(type); },
    async provideTypeHierarchySubtypes(node) { return (await related('typeHierarchy/subtypes', node)).map(type); }
  }));
  if (caps.foldingRangeProvider) add(l.registerFoldingRangeProvider(selector, {
    async provideFoldingRanges(d) {
      const kinds = { imports: v.FoldingRangeKind.Imports, comment: v.FoldingRangeKind.Comment, region: v.FoldingRangeKind.Region };
      return (await list(query('foldingRange', d))).map(r => new v.FoldingRange(r.startLine, r.endLine, kinds[r.kind]));
    }
  }));
  if (caps.selectionRangeProvider) add(l.registerSelectionRangeProvider(selector, {
    async provideSelectionRanges(d, positions) { return (await list(query('selectionRange', d, { positions }))).map(selection); }
  }));
  if (caps.documentHighlightProvider) add(l.registerDocumentHighlightProvider(selector, {
    async provideDocumentHighlights(d, p) {
      return (await list(at('documentHighlight', d, p))).map(h => new v.DocumentHighlight(range(h.range), h.kind - 1));
    }
  }));
  if (caps.documentLinkProvider) add(l.registerDocumentLinkProvider(selector, {
    async provideDocumentLinks(d) {
      return (await list(query('documentLink', d))).map(x => new v.DocumentLink(range(x.range), v.Uri.parse(x.target)));
    }
  }));
  const lens = x => new v.CodeLens(range(x.range), x.command);
  if (caps.codeLensProvider) add(l.registerCodeLensProvider(selector, {
    onDidChangeCodeLenses: refresh.event,
    async provideCodeLenses(d) { return (await list(query('codeLens', d))).map(lens); },
    async resolveCodeLens(x) {
      return lens(await request('codeLens/resolve', { range: wireRange(x.range), command: x.command }));
    }
  }));
}

let server;
async function activate(context) {
  const add = disposable => context.subscriptions.push(disposable);
  const output = v.window.createOutputChannel('Kuda');
  const diagnostics = v.languages.createDiagnosticCollection('kuda');
  const refresh = new v.EventEmitter();
  add(output);
  add(diagnostics);
  add(refresh);
  const root = v.workspace.workspaceFolders?.[0]?.uri;
  const cwd = root?.fsPath;
  const command = config().get('lsp.command', 'kuda');
  const register = (id, handler) => add(v.commands.registerCommand(id, handler));
  function show(value) {
    output.appendLine(typeof value === 'string' ? value : JSON.stringify(value, null, 2));
    output.show(true);
  }
  register('kuda.probe', () => new Promise(resolve => {
    execFile(command, ['lsp', '--probe', '--client', 'vscode', '--json'], { cwd, timeout: 15000 },
      (error, stdout, stderr) => {
        show(error ? stderr || error.message : stdout);
        resolve();
      });
  }));

  server = connect(command, config().get('lsp.args', ['lsp']), cwd, output, diagnostics);
  add(server);
  const { request, notify } = server;
  let result;
  try {
    result = await request('initialize', {
      processId: process.pid, rootUri: root?.toString() || null,
      capabilities: {
        workspace: { symbol: {}, executeCommand: {} },
        textDocument: {
          hover: {}, completion: {}, definition: {}, typeDefinition: {}, implementation: {},
          references: {}, rename: { prepareSupport: true }, documentSymbol: { hierarchicalDocumentSymbolSupport: true },
          codeAction: {}, formatting: {}, signatureHelp: {}, inlayHint: {}, codeLens: {},
          callHierarchy: {}, typeHierarchy: {}, foldingRange: {}, selectionRange: {},
          documentHighlight: {}, documentLink: {},
          semanticTokens: {
            requests: { full: { delta: true } }, formats: ['relative'],
            tokenTypes: ['comment', 'keyword', 'type', 'class', 'enum', 'interface', 'struct',
              'typeParameter', 'parameter', 'variable', 'property', 'enumMember', 'function',
              'method', 'macro', 'string', 'number', 'operator'],
            tokenModifiers: ['declaration', 'definition', 'readonly', 'defaultLibrary', 'modification']
          }
        }
      },
      initializationOptions: { trustedWorkspace: trusted(), inlayHints: hints() }
    });
  } catch (error) {
    await server.dispose();
    throw error;
  }
  notify('initialized', {});
  const matches = d => v.languages.match(selector, d) > 0;
  function sync(name, d, extra = {}) {
    if (!matches(d)) return;
    notify('textDocument/' + name, { textDocument: doc(d), ...extra });
    refresh.fire();
  }
  function open(d) {
    if (matches(d)) sync('didOpen', d, {
      textDocument: { ...doc(d), languageId: d.languageId, version: d.version, text: d.getText() }
    });
  }
  add(v.workspace.onDidOpenTextDocument(open));
  add(v.workspace.onDidChangeTextDocument(({ document: d, contentChanges }) => {
    if (contentChanges.length && matches(d)) sync('didChange', d, {
      textDocument: { ...doc(d), version: d.version },
      contentChanges: contentChanges.map(c => ({ range: wireRange(c.range), text: c.text }))
    });
  }));
  add(v.workspace.onDidSaveTextDocument(d => sync('didSave', d)));
  add(v.workspace.onDidCloseTextDocument(d => {
    if (matches(d)) diagnostics.delete(d.uri);
    sync('didClose', d);
  }));
  add(v.workspace.onDidChangeConfiguration(event => {
    if (event.affectsConfiguration('kuda.inlayHints')) {
      notify('workspace/didChangeConfiguration', { settings: { kuda: { inlayHints: hints() } } });
      refresh.fire();
    }
  }));
  v.workspace.textDocuments.forEach(open);
  registerProviders(add, request, result.capabilities, refresh);
  register('kuda.acidInspect', async () => {
    const editor = v.window.activeTextEditor;
    if (!editor || !matches(editor.document)) return;
    const info = await request('acid/inspect', { ...doc(editor.document), line: editor.selection.active.line + 1 });
    show(info.acidSummary || info);
  });
  for (const id of ['kuda.test.run', 'kuda.test.sim', 'kuda.test.verify', 'kuda.test.bench', 'kuda.test.profile']) {
    register(id, async argument => {
      if (!trusted()) return v.window.showWarningMessage('Kuda tests require workspace trust and kuda.workspace.trusted.');
      if (!argument) {
        const editor = v.window.activeTextEditor;
        if (!editor || !matches(editor.document)) return;
        const lenses = await request('textDocument/codeLens', { textDocument: doc(editor.document) });
        const choices = (lenses || []).filter(x => x.command.command === id).map(x => ({
          label: editor.document.lineAt(x.range.start.line).text.trim(),
          description: 'Line ' + (x.range.start.line + 1), argument: x.command.arguments[0]
        }));
        if (!choices.length) return v.window.showInformationMessage('No matching Kuda tests in this file.');
        argument = (await v.window.showQuickPick(choices))?.argument;
        if (!argument) return;
      }
      const report = await request('workspace/executeCommand', { command: id, arguments: [argument] });
      if (id === 'kuda.test.profile') refresh.fire();
      if (id === 'kuda.test.profile' || id === 'kuda.test.bench') {
        show(report.status.toUpperCase() + ' ' + report.summary);
      } else {
        show(report);
      }
    });
  }
}

function deactivate() {
  return server?.dispose();
}

module.exports = { activate, deactivate };
