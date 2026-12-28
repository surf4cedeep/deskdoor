export type Locale = "pt" | "en";

export type IngressErrorCode =
  | "NODE_STATE_STALE"
  | "NODE_NEEDS_MACHINE_AUTH"
  | "FUNNEL_TIMEOUT"
  | "FUNNEL_ACL_DENIED"
  | "FUNNEL_ERROR"
  | "HTTPS_DISABLED"
  | "TLS_CERT_TIMEOUT"
  | "TLS_CERT_FAILED"
  | "TSNET_BACKEND_ERROR";

export interface Messages {
  brandAlt: string;
  // Window controls
  winMinimize: string;
  winMaximize: string;
  winRestore: string;
  winClose: string;
  // Status badges
  statusOnline: string;
  statusOffline: string;
  statusConnecting: string;
  statusError: string;
  // Topbar
  nodeLabel: string;
  localNodeLabel: string;
  tunnelOff: string;
  copyBaseUrlTitle: string;
  sessionsLabel: string;
  processesLabel: string;
  mcpsBtn: string;
  mcpsAria: string;
  settingsBtn: string;
  settingsAria: string;
  cutNetwork: string;
  cutNetworkActiveTitle: string;
  cutNetworkOfflineTitle: string;
  stopAll: string;
  hotkeyArmedTitle: (label: string) => string;
  hotkeyFallbackTitle: string;
  // Screen 1: Connect Node
  connectTitle: string;
  embeddedVersionTag: string;
  connectDesc: string;
  endpointLabel: string;
  authInBrowser: string;
  authWaiting: string;
  approvalUrlLabel: string;
  copy: string;
  copied: string;
  useAuthKey: string;
  authKeyLabel: string;
  authKeyPlaceholder: string;
  connectBtn: string;
  useRelayZeroConfig: string;
  relayUrlLabel: string;
  relayUrlPlaceholder: string;
  enableRelayBtn: string;
  // Screen 2: Sidebar (Sessions)
  activeSessions: string;
  allFilter: string;
  sessionsEmpty: string;
  remainingTime: (mins: number, secs: number) => string;
  noTimeLimit: string;
  procUnit: string;
  connectedTag: string;
  closeSession: string;
  closeSessionAria: (name: string) => string;
  sessionLevelAria: (name: string) => string;
  sessionLevelTitle: string;
  copyUrl: string;
  copiedUrl: string;
  newSession: string;
  // Screen 2: Approval Queue & Pin Drifts
  approvalQueue: string;
  approvalBlockedHint: string;
  approvalEmpty: string;
  kindShellCommand: string;
  kindFileDiff: string;
  kindMcpTool: (alias: string) => string;
  mcpOriginStdioTag: string;
  mcpOriginHttpTag: string;
  mcpIrreversibleTag: string;
  mcpIrreversibleWarning: string;
  mcpStdioNoSandboxWarning: string;
  outsideWorkspace: string;
  sessionPrefix: string;
  deny: string;
  allowPattern: string;
  allowPatternTitle: (pattern: string) => string;
  allowOnce: string;
  approvalDecideError: (msg: string) => string;
  pinDriftHeading: string;
  pinDriftHint: string;
  pinDriftDesc: (exposed: string, alias: string) => string;
  reapprovePinBtn: string;
  reapprovingPinBtn: string;
  // Screen 2: Chronological Stream
  streamHeading: string;
  streamHint: string;
  streamEmpty: string;
  streamSecAlert: string;
  streamUndo: string;
  streamDenied: (target: string) => string;
  streamFsWrite: string;
  streamFsRead: string;
  streamFsList: string;
  streamShellRunning: string;
  streamShellDone: string;
  streamMcpRunning: (alias: string, tool: string) => string;
  streamMcpDone: (alias: string, tool: string) => string;
  streamMcpOriginBadge: (alias: string, transport: string) => string;
  revert: string;
  reverted: string;
  // Screen 3: New Session Modal
  modalTitle: string;
  modalSubtitle: string;
  sessionNameLabel: string;
  sessionNamePlaceholder: string;
  workspaceLabel: string;
  workspacePlaceholder: string;
  workspaceMissingError: string;
  pickFolderBtn: string;
  pickFolderDialogTitle: string;
  pickFolderError: (msg: string) => string;
  freedomLevelLegend: string;
  levelDesc: {
    L0_READ: string;
    L1_GUARDED: string;
    L2_SCOPED: string;
    L3_UNCHAINED: string;
  };
  l3Warning: string;
  l3ConfirmPrompt: string;
  ttlLabel: string;
  ttlHint: string;
  ttlInfiniteWarning: string;
  ttlNegativeError: string;
  ttlInvalidError: string;
  protectedPathsTitle: string;
  protectedPathsList: string;
  gitStagingTitle: string;
  gitStagingHint: string;
  compactToolsTitle: string;
  compactToolsHint: string;
  multiAiTitle: string;
  multiAiHint: string;
  gitStageBadge: string;
  gitStageApply: string;
  gitStageDiscard: string;
  modalMcpsLegend: string;
  modalMcpsLockedHint: string;
  modalMcpsEmpty: string;
  modalMcpStdioBlockedUac: string;
  modalRemoteMcpNotice: string;
  modalAllowAutoRemoteLabel: string;
  modalAllowAutoRemoteHint: string;
  cancel: string;
  createSession: string;
  creatingSession: string;
  defaultSessionLabel: string;
  // Screen 4: Settings
  settingsTitle: string;
  backToPanel: string;
  backToConnect: string;
  creatorNoteHeading: string;
  creatorMessage: string;
  githubBtn: string;
  githubHint: string;
  openGithubError: (msg: string) => string;
  supportHeading: string;
  supportAssetLabel: string;
  supportAssetValue: string;
  supportWalletLabel: string;
  supportCopy: string;
  supportCopied: string;
  supportCopiedNotice: string;
  supportCopyFailedNotice: string;
  nodeSectionHeading: string;
  nodeStatusSaved: string;
  nodeStatusPending: string;
  nodePersistenceDesc: string;
  createNewNodeBtn: string;
  creatingNewNodeBtn: string;
  confirmNewNodePrompt: (currentNode: string) => string;
  confirmNewNodeBtn: string;
  nodeResetError: (msg: string) => string;
  nodeResetDoneBanner: (oldNode: string, newNode: string) => string;
  nodeResetDoneOfflineBanner: (oldNode: string, newNode: string) => string;
  staleNodeActionBtn: string;
  updatesSectionHeading: string;
  updatesPolicyDesc: string;
  updatesCheckBtn: string;
  updatesCheckingBtn: string;
  updatesUpToDate: (ver: string) => string;
  updatesAvailableTitle: (ver: string) => string;
  updatesApproveDownloadBtn: string;
  updatesDownloadingBtn: string;
  updatesVerifiedNotice: (ver: string, path: string) => string;
  ingressErrors: Record<IngressErrorCode, string>;
  // Screen 5: MCPs Catalog & Review
  mcpsTitle: string;
  mcpsSubtitle: string;
  mcpsAddBtn: string;
  mcpsEmpty: string;
  mcpsVaultLabel: (backend: string, ok: boolean) => string;
  mcpsVaultUnavailableAlert: (err: string) => string;
  mcpsCatalogNote: string;
  mcpsEditBtn: string;
  mcpsDeleteBtn: string;
  mcpsConfirmDeleteBtn: string;
  mcpsEnabledCount: (enabled: number, total: number) => string;
  mcpsSecretSavedBadge: string;
  mcpsSecretEnvCount: (n: number) => string;
  mcpsFormAddTitle: string;
  mcpsFormEditTitle: (alias: string) => string;
  mcpsTransportLabel: string;
  mcpsTransportStdio: string;
  mcpsTransportStdioSub: string;
  mcpsTransportHttp: string;
  mcpsTransportHttpSub: string;
  mcpsAliasLabel: string;
  mcpsAliasPlaceholder: string;
  mcpsAliasPrefixHint: (alias: string) => string;
  mcpsDisplayNameLabel: string;
  mcpsDisplayNamePlaceholder: string;
  mcpsStdioBanner: string;
  mcpsStdioUacBanner: string;
  mcpsHttpBanner: string;
  mcpsCmdLabel: string;
  mcpsCmdPlaceholder: string;
  mcpsArgsLabel: string;
  mcpsArgsPlaceholder: string;
  mcpsCwdLabel: string;
  mcpsCwdPlaceholder: string;
  mcpsPlainEnvLabel: string;
  mcpsPlainEnvHint: string;
  mcpsSecretEnvLabel: string;
  mcpsSecretEnvHint: string;
  mcpsSecretKeyPlaceholder: string;
  mcpsSecretValPlaceholder: string;
  mcpsAddVarBtn: string;
  mcpsRemoveBtn: string;
  mcpsUrlLabel: string;
  mcpsUrlPlaceholder: string;
  mcpsAuthToggleLabel: string;
  mcpsAuthPresetBearer: string;
  mcpsAuthPresetApiKey: string;
  mcpsAuthHeaderLabel: string;
  mcpsAuthPrefixLabel: string;
  mcpsAuthSecretLabel: string;
  mcpsAuthSecretKeepPlaceholder: string;
  mcpsAuthSecretNewPlaceholder: string;
  mcpsAuthClearBtn: string;
  mcpsDiscoverBtn: string;
  mcpsDiscoveringBtn: string;
  mcpsToolsHeading: string;
  mcpsToolsHint: string;
  mcpsToolsEmpty: string;
  mcpsToolColName: string;
  mcpsToolColEnabled: string;
  mcpsToolColApproval: string;
  mcpsToolPinChangedBadge: string;
  mcpsSaveBtn: string;
  mcpsSavingBtn: string;
}

const PT_MESSAGES: Messages = {
  brandAlt: "Ícone DeskDoor",
  winMinimize: "Minimizar",
  winMaximize: "Maximizar",
  winRestore: "Restaurar",
  winClose: "Fechar",
  statusOnline: "ONLINE PÚBLICO",
  statusOffline: "OFFLINE",
  statusConnecting: "CONECTANDO",
  statusError: "ERRO",
  nodeLabel: "Nó",
  localNodeLabel: "Nó local",
  tunnelOff: "túnel desligado",
  copyBaseUrlTitle: "Clique para copiar a URL base do nó",
  sessionsLabel: "Sessões",
  processesLabel: "Processos",
  mcpsBtn: "MCPs",
  mcpsAria: "Gerenciar servidores MCP agregados",
  settingsBtn: "Ajustes",
  settingsAria: "Abrir tela de Ajustes",
  cutNetwork: "CORTAR REDE",
  cutNetworkActiveTitle: "Fechar túnel público Funnel imediatamente",
  cutNetworkOfflineTitle: "Rede pública já está cortada (OFFLINE)",
  stopAll: "STOP ALL",
  hotkeyArmedTitle: (label) => `Atalho global armado: ${label}`,
  hotkeyFallbackTitle: "Atalho local Ctrl+Alt+Shift+K ativo na janela",
  connectTitle: "Conectar nó",
  embeddedVersionTag: "v0.1.3 · EMBUTIDO",
  connectDesc:
    "O nó roda embutido direto no aplicativo, sem daemon em segundo plano — nada liga ou aceita conexões sozinho.",
  endpointLabel: "Endpoint",
  authInBrowser: "Autenticar no navegador",
  authWaiting: "Aguardando aprovação...",
  approvalUrlLabel: "URL de aprovação do nó",
  copy: "Copiar",
  copied: "Copiada",
  useAuthKey: "Usar Auth Key",
  authKeyLabel: "Chave de autenticação do nó",
  authKeyPlaceholder: "tskey-auth-••••••••••••••••••••",
  connectBtn: "Conectar",
  useRelayZeroConfig: "Usar Relay zero-config",
  relayUrlLabel: "URL do servidor Relay (sem conta Tailscale)",
  relayUrlPlaceholder: "https://relay.seudominio.com",
  enableRelayBtn: "Ativar Relay",
  activeSessions: "Sessões Ativas",
  allFilter: "Todas",
  sessionsEmpty:
    "Nenhuma sessão ativa em memória. O túnel público permanece desligado (auto-sleep).",
  remainingTime: (mins, secs) =>
    `${String(mins).padStart(2, "0")}m ${String(secs).padStart(2, "0")}s restantes`,
  noTimeLimit: "sem limite",
  procUnit: "proc",
  connectedTag: "conectado",
  closeSession: "Encerrar",
  closeSessionAria: (name) => `Encerrar sessão ${name}`,
  sessionLevelAria: (name) => `Nível da sessão ${name}`,
  sessionLevelTitle: "Alterar nível de liberdade da sessão",
  copyUrl: "Copiar URL",
  copiedUrl: "Copiada",
  newSession: "Nova Sessão",
  approvalQueue: "Fila de Aprovação",
  approvalBlockedHint: "EXECUÇÃO BLOQUEADA ATÉ CONFIRMAÇÃO",
  approvalEmpty: "Nenhuma ação aguardando aprovação no momento.",
  kindShellCommand: "Comando Shell",
  kindFileDiff: "Diff de Arquivo",
  kindMcpTool: (alias) => `MCP · ${alias}`,
  mcpOriginStdioTag: "STDIO · SEM SANDBOX",
  mcpOriginHttpTag: "HTTP REMOTO",
  mcpIrreversibleTag: "IRREVERSÍVEL",
  mcpIrreversibleWarning:
    "Ação externa via MCP agregado: o DeskDoor não consegue reverter esta chamada após aprovar.",
  mcpStdioNoSandboxWarning:
    "MCP local (stdio) roda fora de sandbox com as permissões do seu usuário e a ação é irreversível.",
  outsideWorkspace: "Fora do Workspace",
  sessionPrefix: "sessão:",
  deny: "Negar",
  allowPattern: "Permitir padrão",
  allowPatternTitle: (pattern) => `Permitir "${pattern}" nesta sessão`,
  allowOnce: "Permitir 1x",
  approvalDecideError: (msg) =>
    `Essa aprovação já expirou ou o cliente desistiu — nada foi executado. (${msg})`,
  pinDriftHeading: "Pin SHA-256 Alterado (Bloqueado)",
  pinDriftHint: "REAPROVAÇÃO EXPLÍCITA COM DIFF OBRIGATÓRIA",
  pinDriftDesc: (exposed, alias) =>
    `A definição de ${exposed} (MCP ${alias}) mudou desde o pin aprovado e foi bloqueada automaticamente.`,
  reapprovePinBtn: "Reaprovar novo pin",
  reapprovingPinBtn: "Reaprovando...",
  streamHeading: "Stream Cronológico",
  streamHint: "REGISTRO DE EXECUÇÃO EM TEMPO REAL",
  streamEmpty:
    "Nenhuma atividade registrada. Crie uma sessão e conecte a URL MCP no cliente.",
  streamSecAlert: "Tentativa bloqueada no endpoint MCP",
  streamUndo: "Escrita revertida pelo operador",
  streamDenied: (target) => `Ação bloqueada (${target})`,
  streamFsWrite: "Escrita aplicada em arquivo",
  streamFsRead: "Leitura de arquivo executada",
  streamFsList: "Listagem de diretório executada",
  streamShellRunning: "Comando em execução no shell local",
  streamShellDone: "Comando executado no shell local",
  streamMcpRunning: (alias, tool) => `Executando ${alias}__${tool}`,
  streamMcpDone: (alias, tool) => `Chamada MCP concluída (${alias}__${tool})`,
  streamMcpOriginBadge: (alias, transport) =>
    `MCP · ${alias} (${transport.toUpperCase()})`,
  revert: "Reverter",
  reverted: "revertido",
  modalTitle: "Nova Sessão",
  modalSubtitle: "CONFIGURAÇÃO DE ESCOPO",
  sessionNameLabel: "Nome da sessão",
  sessionNamePlaceholder: "ex: api-auth-refactor",
  workspaceLabel: "Pasta de trabalho",
  workspacePlaceholder: "~/caminho/do/projeto",
  workspaceMissingError:
    "Pasta de trabalho obrigatória: nenhuma pasta foi informada. Selecione ou digite uma pasta existente antes de criar a sessão.",
  pickFolderBtn: "Pasta...",
  pickFolderDialogTitle: "Selecionar pasta de trabalho da sessão",
  pickFolderError: (msg) => `Falha ao abrir seletor de pasta: ${msg}`,
  freedomLevelLegend: "Nível de liberdade",
  levelDesc: {
    L0_READ: "Somente leitura de arquivos e inspeção de estado.",
    L1_GUARDED: "Escrita e comandos exigem aprovação explícita.",
    L2_SCOPED: "Execução automática na pasta; ações externas pedem aval.",
    L3_UNCHAINED: "Execução direta sem aprovação dentro do escopo.",
  },
  l3Warning:
    "Aviso L3 UNCHAINED: execução direta sem aprovação dentro do escopo.",
  l3ConfirmPrompt:
    "Aviso L3 UNCHAINED: execução direta sem aprovação dentro do escopo. Confirmar?",
  ttlLabel: "Tempo limite (minutos)",
  ttlHint: "0 = sem limite",
  ttlInfiniteWarning: "Sem limite: a sessão fica aberta até você encerrar ou fechar o app. A URL é a chave.",
  ttlNegativeError:
    "Tempo limite negativo não é aceito: o valor não pode ser menor que 0. Informe 0 para sem limite ou um número inteiro de minutos (ex.: 30).",
  ttlInvalidError:
    "Tempo limite inválido: digite um número inteiro em minutos. Informe 0 para sem limite ou um valor positivo (ex.: 30).",
  protectedPathsTitle: "Trava de caminhos protegidos",
  protectedPathsList: "~/.ssh · ~/.aws · /etc · .env · config DeskDoor",
  gitStagingTitle: "Staging Git (worktree isolado)",
  gitStagingHint: "Edita numa cópia Git efêmera; aplica no repo real só quando você mandar",
  compactToolsTitle: "Modo compacto (2 ferramentas)",
  compactToolsHint: "IA web pede permissão uma vez: deskdoor_read + deskdoor_act",
  multiAiTitle: "Multi-IA (blackboard + handoff)",
  multiAiHint: "Desligado: sessão solo, sem blackboard/handoff na lista",
  gitStageBadge: "GIT STAGE",
  gitStageApply: "Aplicar",
  gitStageDiscard: "Descartar",
  modalMcpsLegend: "MCPs agregados nesta sessão",
  modalMcpsLockedHint: "TRAVADOS NA CRIAÇÃO · ZERO CONEXÃO EM SEGUNDO PLANO",
  modalMcpsEmpty:
    "Nenhum MCP cadastrado ainda. Configure na aba MCPs se quiser agregar ferramentas.",
  modalMcpStdioBlockedUac: "bloqueado sob UAC/root",
  modalRemoteMcpNotice:
    "MCP remoto selecionado: shell_exec e fs_write serão forçados em aprovação nesta sessão para evitar execução indireta automática.",
  modalAllowAutoRemoteLabel:
    "Liberar automático em shell_exec/fs_write com MCP remoto",
  modalAllowAutoRemoteHint:
    "Desmarcado por padrão. Marque somente se você assumir o risco de prompt injection remoto.",
  cancel: "Cancelar",
  createSession: "Criar sessão",
  creatingSession: "Criando...",
  defaultSessionLabel: "sessao-mcp",
  settingsTitle: "Ajustes",
  backToPanel: "Voltar ao Painel",
  backToConnect: "Voltar",
  creatorNoteHeading: "Sobre o DeskDoor",
  creatorMessage:
    "Fiz o DeskDoor porque eu precisava em um caso específico. E talvez te ajude. É aberto, é simples, e roda só quando você abre. Se te ajudar, apoia aí. Na raiz o caminho é livre.",
  githubBtn: "GitHub",
  githubHint: "Código-fonte aberto no GitHub",
  openGithubError: (msg) =>
    `Não foi possível abrir o navegador (${msg}). Acesse https://github.com/surf4cedeep/deskdoor manualmente.`,
  supportHeading: "Apoiar o projeto",
  supportAssetLabel: "Rede",
  supportAssetValue: "USDT · BNB Smart Chain (BEP20)",
  supportWalletLabel: "Carteira",
  supportCopy: "Copiar",
  supportCopied: "Copiado",
  supportCopiedNotice: "Endereço copiado para a área de transferência.",
  supportCopyFailedNotice:
    "Não foi possível copiar automaticamente. Selecione o endereço acima e use Ctrl+C.",
  nodeSectionHeading: "Nó da rede",
  nodeStatusSaved: "Persistente · salvo",
  nodeStatusPending: "Aguardando autenticação",
  nodePersistenceDesc:
    "O mesmo nó é mantido entre aberturas e instalações. Crie outro só se quiser trocar de identidade.",
  createNewNodeBtn: "Criar novo nó",
  creatingNewNodeBtn: "Trocando nó...",
  confirmNewNodePrompt: (currentNode) =>
    `O nó atual (${currentNode}) será desconectado da rede, sessões ativas serão encerradas e um novo nó precisará ser autenticado.`,
  confirmNewNodeBtn: "Confirmar novo nó",
  nodeResetError: (msg) => `Falha ao criar novo nó: ${msg}`,
  nodeResetDoneBanner: (oldNode, newNode) =>
    `Nó anterior (${oldNode}) desconectado. Autentique o novo nó (${newNode}).`,
  nodeResetDoneOfflineBanner: (oldNode, newNode) =>
    `Estado local do nó anterior (${oldNode}) removido (logout remoto indisponível offline). Autentique o novo nó (${newNode}).`,
  staleNodeActionBtn: "Criar novo nó",
  updatesSectionHeading: "Atualizações",
  updatesPolicyDesc:
    "Só verifica com o app aberto quando você clicar. Manifesto assinado em Ed25519; nenhum download ou instalação ocorre sem sua aprovação.",
  updatesCheckBtn: "Verificar atualizações",
  updatesCheckingBtn: "Verificando...",
  updatesUpToDate: (ver) => `DeskDoor v${ver} já está atualizado (assinatura Ed25519 verificada).`,
  updatesAvailableTitle: (ver) => `Nova versão disponível: v${ver} (assinatura Ed25519 válida)`,
  updatesApproveDownloadBtn: "Aprovar e baixar",
  updatesDownloadingBtn: "Baixando e verificando...",
  updatesVerifiedNotice: (ver, path) =>
    `v${ver} verificada (Ed25519 + SHA-256) e salva em: ${path}`,
  ingressErrors: {
    NODE_STATE_STALE:
      'Estado local do nó está obsoleto ou foi removido no Tailscale (reautenticação exigida). Próximo passo: clique em "Criar novo nó" para limpar o estado antigo e autenticar novamente.',
    NODE_NEEDS_MACHINE_AUTH:
      'Nó aguardando aprovação de dispositivo no console do Tailscale. Próximo passo: aprove este nó na lista Machines do Tailscale ou clique em "Criar novo nó".',
    FUNNEL_TIMEOUT:
      'Timeout conectando o nó ao Tailscale Funnel. Próximo passo: verifique sua conexão com a internet, confirme MagicDNS/HTTPS na Tailnet e, se o nó foi apagado no Tailscale, clique em "Criar novo nó".',
    FUNNEL_ACL_DENIED:
      "Funnel bloqueado na ACL da Tailnet para este nó. Próximo passo: habilite nodeAttrs funnel na ACL do Tailscale (Access Controls) e tente novamente.",
    FUNNEL_ERROR:
      'Falha ao abrir o túnel público Funnel na Tailnet. Próximo passo: verifique sua conexão e o status do nó no console do Tailscale, ou clique em "Criar novo nó".',
    HTTPS_DISABLED:
      "MagicDNS ou HTTPS Certificates estão desativados na sua Tailnet. Próximo passo: ative MagicDNS e HTTPS Certificates na aba DNS do console do Tailscale e tente novamente.",
    TLS_CERT_TIMEOUT:
      "Timeout emitindo certificado TLS Let's Encrypt para o nó. Próximo passo: confirme MagicDNS e HTTPS Certificates na aba DNS do Tailscale e tente criar a sessão novamente.",
    TLS_CERT_FAILED:
      "Falha emitindo certificado TLS para o nó na Tailnet. Próximo passo: confirme DNS/HTTPS no console do Tailscale e aguarde 1 minuto caso tenha havido emissões repetidas.",
    TSNET_BACKEND_ERROR:
      'Erro reportado pelo nó Tailscale embutido. Próximo passo: verifique o status do nó no console do Tailscale; se foi revogado ou removido, clique em "Criar novo nó".',
  },
  mcpsTitle: "MCPs Agregados",
  mcpsSubtitle: "CATÁLOGO PERSISTIDO (0600) · RUNTIME EFÊMERO POR SESSÃO",
  mcpsAddBtn: "Adicionar MCP",
  mcpsEmpty:
    "Nenhum servidor MCP cadastrado. Adicione um servidor local (stdio) ou remoto (Streamable HTTP) para habilitar ferramentas com prefixo alias__.",
  mcpsVaultLabel: (backend, ok) =>
    ok
      ? `Cofre: ${backend || "sistema"}`
      : `Cofre indisponível (${backend || "fail-closed"})`,
  mcpsVaultUnavailableAlert: (err) =>
    `Cofre do sistema indisponível (fail-closed): ${err}. Credenciais não serão salvas em texto claro.`,
  mcpsCatalogNote:
    "Nada conecta sozinho: MCPs só sobem quando marcados ao criar uma sessão (ou ao clicar em Descobrir tools). Fechou ou acionou STOP ALL, tudo cai sem órfãos.",
  mcpsEditBtn: "Revisar / Editar",
  mcpsDeleteBtn: "Remover",
  mcpsConfirmDeleteBtn: "Confirmar remoção",
  mcpsEnabledCount: (enabled, total) => `${enabled}/${total} habilitadas`,
  mcpsSecretSavedBadge: "Segredo no cofre",
  mcpsSecretEnvCount: (n) => `${n} env secreto(s) no cofre`,
  mcpsFormAddTitle: "Cadastrar servidor MCP",
  mcpsFormEditTitle: (alias) => `Revisar MCP: ${alias}`,
  mcpsTransportLabel: "Transporte",
  mcpsTransportStdio: "Local (stdio)",
  mcpsTransportStdioSub: "Subprocesso local com ambiente limpo e Job/PGID.",
  mcpsTransportHttp: "Remoto (Streamable HTTP)",
  mcpsTransportHttpSub: "Endpoint HTTPS com auth Bearer / API Key no cofre.",
  mcpsAliasLabel: "Alias (prefixo obrigatório)",
  mcpsAliasPlaceholder: "ex: github, postgres, docs",
  mcpsAliasPrefixHint: (alias) =>
    `Exposto como ${alias || "alias"}__<ferramenta>. Reservados e "__" são bloqueados.`,
  mcpsDisplayNameLabel: "Nome de exibição (opcional)",
  mcpsDisplayNamePlaceholder: "ex: GitHub MCP Oficial",
  mcpsStdioBanner:
    "Aviso irreversível e sem sandbox (stdio): o processo roda fora de sandbox com as permissões do seu usuário e ações executadas não podem ser revertidas pelo DeskDoor.",
  mcpsStdioUacBanner:
    "DeskDoor está rodando elevado (UAC/root): servidores stdio ficam bloqueados até haver spawn des-elevado comprovado.",
  mcpsHttpBanner:
    "Ações remotas são irreversíveis (Reverter não se aplica). Apenas tools são aceitas (sampling rejeitado; resources e prompts fora). Sessões com MCP remoto forçam aprovação em shell_exec/fs_write.",
  mcpsCmdLabel: "Comando executável",
  mcpsCmdPlaceholder: "ex: npx, node, python ou caminho absoluto",
  mcpsArgsLabel: "Argumentos (um por linha)",
  mcpsArgsPlaceholder: "-y\n@modelcontextprotocol/server-github",
  mcpsCwdLabel: "Pasta de trabalho do processo (opcional)",
  mcpsCwdPlaceholder: "vazio = padrão",
  mcpsPlainEnvLabel: "Variáveis de ambiente comuns (CHAVE=valor, uma por linha)",
  mcpsPlainEnvHint:
    "Ambiente do processo parte limpo (sem herdar segredos da sua máquina).",
  mcpsSecretEnvLabel: "Variáveis secretas (cofre do sistema -> RAM)",
  mcpsSecretEnvHint:
    "Valores nunca vão para upstreams.json, frontend, stream ou logs.",
  mcpsSecretKeyPlaceholder: "NOME_DA_VAR (ex: GITHUB_TOKEN)",
  mcpsSecretValPlaceholder: "valor secreto (fica só no cofre)",
  mcpsAddVarBtn: "Adicionar segredo",
  mcpsRemoveBtn: "Remover",
  mcpsUrlLabel: "URL Streamable HTTP",
  mcpsUrlPlaceholder: "https://mcp.exemplo.com/mcp",
  mcpsAuthToggleLabel:
    "Autenticação remota (v1: Bearer / API Key — par único header/prefixo/segredo)",
  mcpsAuthPresetBearer: "Bearer",
  mcpsAuthPresetApiKey: "API Key",
  mcpsAuthHeaderLabel: "Header HTTP",
  mcpsAuthPrefixLabel: "Prefixo (opcional)",
  mcpsAuthSecretLabel: "Segredo (cofre do sistema)",
  mcpsAuthSecretKeepPlaceholder:
    "Segredo salvo no cofre — preencha só para trocar",
  mcpsAuthSecretNewPlaceholder: "Cole o token ou API key (vai direto pro cofre)",
  mcpsAuthClearBtn: "Limpar segredo",
  mcpsDiscoverBtn: "Descobrir tools e gerar pins SHA-256",
  mcpsDiscoveringBtn: "Inspecionando...",
  mcpsToolsHeading: "Revisão de ferramentas e pins SHA-256",
  mcpsToolsHint:
    "Padrão: aprovar tudo. Ferramenta desmarcada nem aparece no tools/list.",
  mcpsToolsEmpty:
    "Nenhuma ferramenta listada ainda. Clique em Descobrir tools para inspecionar e fixar o SHA-256.",
  mcpsToolColName: "Ferramenta (alias__nome) · SHA-256",
  mcpsToolColEnabled: "Habilitar",
  mcpsToolColApproval: "Exigir aprovação",
  mcpsToolPinChangedBadge: "PIN ALTERADO",
  mcpsSaveBtn: "Salvar MCP",
  mcpsSavingBtn: "Salvando...",
};

const EN_MESSAGES: Messages = {
  brandAlt: "DeskDoor Icon",
  winMinimize: "Minimize",
  winMaximize: "Maximize",
  winRestore: "Restore",
  winClose: "Close",
  statusOnline: "ONLINE PUBLIC",
  statusOffline: "OFFLINE",
  statusConnecting: "CONNECTING",
  statusError: "ERROR",
  nodeLabel: "Node",
  localNodeLabel: "Local node",
  tunnelOff: "tunnel off",
  copyBaseUrlTitle: "Click to copy node base URL",
  sessionsLabel: "Sessions",
  processesLabel: "Processes",
  mcpsBtn: "MCPs",
  mcpsAria: "Manage aggregated MCP servers",
  settingsBtn: "Settings",
  settingsAria: "Open Settings screen",
  cutNetwork: "CUT NETWORK",
  cutNetworkActiveTitle: "Close public Funnel tunnel immediately",
  cutNetworkOfflineTitle: "Public network is already cut (OFFLINE)",
  stopAll: "STOP ALL",
  hotkeyArmedTitle: (label) => `Global shortcut armed: ${label}`,
  hotkeyFallbackTitle: "Local Ctrl+Alt+Shift+K shortcut active in window",
  connectTitle: "Connect node",
  embeddedVersionTag: "v0.1.3 · EMBEDDED",
  connectDesc:
    "The node runs embedded directly inside the app with no background daemon — nothing starts or accepts connections on its own.",
  endpointLabel: "Endpoint",
  authInBrowser: "Authenticate in browser",
  authWaiting: "Awaiting approval...",
  approvalUrlLabel: "Node approval URL",
  copy: "Copy",
  copied: "Copied",
  useAuthKey: "Use Auth Key",
  authKeyLabel: "Node authentication key",
  authKeyPlaceholder: "tskey-auth-••••••••••••••••••••",
  connectBtn: "Connect",
  useRelayZeroConfig: "Use zero-config Relay",
  relayUrlLabel: "Relay server URL (no Tailscale account needed)",
  relayUrlPlaceholder: "https://relay.yourdomain.com",
  enableRelayBtn: "Enable Relay",
  activeSessions: "Active Sessions",
  allFilter: "All",
  sessionsEmpty:
    "No active sessions in memory. The public tunnel stays off (auto-sleep).",
  remainingTime: (mins, secs) =>
    `${String(mins).padStart(2, "0")}m ${String(secs).padStart(2, "0")}s left`,
  noTimeLimit: "no limit",
  procUnit: "proc",
  connectedTag: "connected",
  closeSession: "Close",
  closeSessionAria: (name) => `Close session ${name}`,
  sessionLevelAria: (name) => `Freedom level for ${name}`,
  sessionLevelTitle: "Change session freedom level",
  copyUrl: "Copy URL",
  copiedUrl: "Copied",
  newSession: "New Session",
  approvalQueue: "Approval Queue",
  approvalBlockedHint: "EXECUTION BLOCKED UNTIL CONFIRMED",
  approvalEmpty: "No actions awaiting approval right now.",
  kindShellCommand: "Shell Command",
  kindFileDiff: "File Diff",
  kindMcpTool: (alias) => `MCP · ${alias}`,
  mcpOriginStdioTag: "STDIO · UNSANDBOXED",
  mcpOriginHttpTag: "REMOTE HTTP",
  mcpIrreversibleTag: "IRREVERSIBLE",
  mcpIrreversibleWarning:
    "External aggregated MCP action: DeskDoor cannot revert this call after approval.",
  mcpStdioNoSandboxWarning:
    "Local stdio MCP runs unsandboxed with your user permissions and its actions are irreversible.",
  outsideWorkspace: "Outside Workspace",
  sessionPrefix: "session:",
  deny: "Deny",
  allowPattern: "Allow pattern",
  allowPatternTitle: (pattern) => `Allow "${pattern}" in this session`,
  allowOnce: "Allow 1x",
  approvalDecideError: (msg) =>
    `This approval already expired or the client gave up — nothing was executed. (${msg})`,
  pinDriftHeading: "SHA-256 Pin Changed (Blocked)",
  pinDriftHint: "EXPLICIT REAPPROVAL WITH DIFF REQUIRED",
  pinDriftDesc: (exposed, alias) =>
    `The definition of ${exposed} (MCP ${alias}) changed since its pinned hash and was blocked automatically.`,
  reapprovePinBtn: "Reapprove new pin",
  reapprovingPinBtn: "Reapproving...",
  streamHeading: "Chronological Stream",
  streamHint: "REAL-TIME EXECUTION LOG",
  streamEmpty:
    "No activity recorded. Create a session and connect the MCP URL in your client.",
  streamSecAlert: "Blocked attempt on MCP endpoint",
  streamUndo: "Write reverted by operator",
  streamDenied: (target) => `Action blocked (${target})`,
  streamFsWrite: "Write applied to file",
  streamFsRead: "File read executed",
  streamFsList: "Directory listing executed",
  streamShellRunning: "Command running in local shell",
  streamShellDone: "Command executed in local shell",
  streamMcpRunning: (alias, tool) => `Running ${alias}__${tool}`,
  streamMcpDone: (alias, tool) => `MCP call completed (${alias}__${tool})`,
  streamMcpOriginBadge: (alias, transport) =>
    `MCP · ${alias} (${transport.toUpperCase()})`,
  revert: "Revert",
  reverted: "reverted",
  modalTitle: "New Session",
  modalSubtitle: "SCOPE CONFIGURATION",
  sessionNameLabel: "Session name",
  sessionNamePlaceholder: "e.g. api-auth-refactor",
  workspaceLabel: "Working folder",
  workspacePlaceholder: "~/path/to/project",
  workspaceMissingError:
    "Working folder is required: no folder was provided. Select or enter an existing folder before creating the session.",
  pickFolderBtn: "Folder...",
  pickFolderDialogTitle: "Select session working folder",
  pickFolderError: (msg) => `Failed to open folder picker: ${msg}`,
  freedomLevelLegend: "Freedom level",
  levelDesc: {
    L0_READ: "Read-only file access and state inspection.",
    L1_GUARDED: "Writes and commands require explicit approval.",
    L2_SCOPED: "Automatic execution inside folder; external actions ask approval.",
    L3_UNCHAINED: "Direct execution without approval inside scope.",
  },
  l3Warning:
    "L3 UNCHAINED warning: direct execution without approval inside scope.",
  l3ConfirmPrompt:
    "L3 UNCHAINED warning: direct execution without approval inside scope. Confirm?",
  ttlLabel: "Time limit (minutes)",
  ttlHint: "0 = no limit",
  ttlInfiniteWarning: "No limit: the session stays open until you end it or close the app. The URL is the key.",
  ttlNegativeError:
    "Negative time limit is not allowed: value cannot be below 0. Enter 0 for no limit or a whole number of minutes (e.g. 30).",
  ttlInvalidError:
    "Invalid time limit: enter a whole number of minutes. Use 0 for no limit or a positive value (e.g. 30).",
  protectedPathsTitle: "Protected paths lock",
  protectedPathsList: "~/.ssh · ~/.aws · /etc · .env · DeskDoor config",
  gitStagingTitle: "Git Staging (isolated worktree)",
  gitStagingHint: "Edits an ephemeral Git worktree; applies to real repo only when you approve",
  compactToolsTitle: "Compact mode (2 tools)",
  compactToolsHint: "Web AI asks permission once: deskdoor_read + deskdoor_act",
  multiAiTitle: "Multi-AI (blackboard + handoff)",
  multiAiHint: "Off: solo session, no blackboard/handoff in the list",
  gitStageBadge: "GIT STAGE",
  gitStageApply: "Apply",
  gitStageDiscard: "Discard",
  modalMcpsLegend: "Aggregated MCPs in this session",
  modalMcpsLockedHint: "LOCKED AT CREATION · ZERO BACKGROUND CONNECTIONS",
  modalMcpsEmpty:
    "No MCP servers configured yet. Configure them in the MCPs screen to aggregate tools.",
  modalMcpStdioBlockedUac: "blocked under UAC/root",
  modalRemoteMcpNotice:
    "Remote MCP selected: shell_exec and fs_write are forced into approval for this session to prevent indirect automatic execution.",
  modalAllowAutoRemoteLabel:
    "Allow automatic shell_exec/fs_write with remote MCP",
  modalAllowAutoRemoteHint:
    "Unchecked by default. Check only if you explicitly accept remote prompt-injection risk.",
  cancel: "Cancel",
  createSession: "Create session",
  creatingSession: "Creating...",
  defaultSessionLabel: "mcp-session",
  settingsTitle: "Settings",
  backToPanel: "Back to Panel",
  backToConnect: "Back",
  creatorNoteHeading: "About DeskDoor",
  creatorMessage:
    "I built DeskDoor because I needed it for a specific case. Maybe it helps you too. It's open, it's simple, and it only runs when you open it. If it helps you, consider supporting it. At the root, the path is free.",
  githubBtn: "GitHub",
  githubHint: "Open-source repository on GitHub",
  openGithubError: (msg) =>
    `Could not open browser (${msg}). Visit https://github.com/surf4cedeep/deskdoor manually.`,
  supportHeading: "Support the project",
  supportAssetLabel: "Network",
  supportAssetValue: "USDT · BNB Smart Chain (BEP20)",
  supportWalletLabel: "Wallet",
  supportCopy: "Copy",
  supportCopied: "Copied",
  supportCopiedNotice: "Address copied to clipboard.",
  supportCopyFailedNotice:
    "Could not copy automatically. Select the address above and press Ctrl+C.",
  nodeSectionHeading: "Network node",
  nodeStatusSaved: "Persistent · saved",
  nodeStatusPending: "Awaiting authentication",
  nodePersistenceDesc:
    "The same node is kept across reopens and installations. Create another only if you want to switch identity.",
  createNewNodeBtn: "Create new node",
  creatingNewNodeBtn: "Switching node...",
  confirmNewNodePrompt: (currentNode) =>
    `The current node (${currentNode}) will be logged out, active sessions will be closed, and a new node will need to be authenticated.`,
  confirmNewNodeBtn: "Confirm new node",
  nodeResetError: (msg) => `Failed to create new node: ${msg}`,
  nodeResetDoneBanner: (oldNode, newNode) =>
    `Previous node (${oldNode}) logged out. Authenticate the new node (${newNode}).`,
  nodeResetDoneOfflineBanner: (oldNode, newNode) =>
    `Local state for previous node (${oldNode}) cleared (remote logout unavailable offline). Authenticate the new node (${newNode}).`,
  staleNodeActionBtn: "Create new node",
  updatesSectionHeading: "Updates",
  updatesPolicyDesc:
    "Checks only while the app is open when you click. Ed25519-signed manifest; nothing downloads or installs without your explicit approval.",
  updatesCheckBtn: "Check for updates",
  updatesCheckingBtn: "Checking...",
  updatesUpToDate: (ver) => `DeskDoor v${ver} is up to date (Ed25519 signature verified).`,
  updatesAvailableTitle: (ver) => `New version available: v${ver} (valid Ed25519 signature)`,
  updatesApproveDownloadBtn: "Approve & download",
  updatesDownloadingBtn: "Downloading & verifying...",
  updatesVerifiedNotice: (ver, path) =>
    `v${ver} verified (Ed25519 + SHA-256) and saved to: ${path}`,
  ingressErrors: {
    NODE_STATE_STALE:
      'Local node state is stale or was deleted in Tailscale (re-authentication required). Next step: click "Create new node" to clear the old state and authenticate again.',
    NODE_NEEDS_MACHINE_AUTH:
      'Node is waiting for machine approval in the Tailscale console. Next step: approve this node under Machines in Tailscale or click "Create new node".',
    FUNNEL_TIMEOUT:
      'Timed out connecting the node to Tailscale Funnel. Next step: check your internet connection, confirm MagicDNS/HTTPS in your Tailnet, or click "Create new node" if the node was deleted in Tailscale.',
    FUNNEL_ACL_DENIED:
      "Funnel is blocked by your Tailnet ACL for this node. Next step: enable nodeAttrs funnel in Tailscale Access Controls and try again.",
    FUNNEL_ERROR:
      'Failed to open the public Funnel tunnel on your Tailnet. Next step: check your connection and node status in the Tailscale console, or click "Create new node".',
    HTTPS_DISABLED:
      "MagicDNS or HTTPS Certificates are disabled on your Tailnet. Next step: enable MagicDNS and HTTPS Certificates on the DNS tab in the Tailscale console and try again.",
    TLS_CERT_TIMEOUT:
      "Timed out issuing a Let's Encrypt TLS certificate for this node. Next step: confirm MagicDNS and HTTPS Certificates on the Tailscale DNS tab and try creating the session again.",
    TLS_CERT_FAILED:
      "Failed to issue a TLS certificate for this node on your Tailnet. Next step: confirm DNS/HTTPS in the Tailscale console and wait 1 minute if repeated certificate requests occurred.",
    TSNET_BACKEND_ERROR:
      'Error reported by the embedded Tailscale node. Next step: check the node status in the Tailscale console; if it was revoked or deleted, click "Create new node".',
  },
  mcpsTitle: "Aggregated MCPs",
  mcpsSubtitle: "PERSISTED CATALOG (0600) · EPHEMERAL PER-SESSION RUNTIME",
  mcpsAddBtn: "Add MCP",
  mcpsEmpty:
    "No MCP servers configured. Add a local (stdio) or remote (Streamable HTTP) server to expose tools with the alias__ prefix.",
  mcpsVaultLabel: (backend, ok) =>
    ok
      ? `Vault: ${backend || "system"}`
      : `Vault unavailable (${backend || "fail-closed"})`,
  mcpsVaultUnavailableAlert: (err) =>
    `System vault unavailable (fail-closed): ${err}. Credentials will never be saved in plaintext.`,
  mcpsCatalogNote:
    "Nothing connects on its own: MCPs only start when checked at session creation (or when clicking Discover tools). Closing the app or triggering STOP ALL tears down everything with zero orphans.",
  mcpsEditBtn: "Review / Edit",
  mcpsDeleteBtn: "Remove",
  mcpsConfirmDeleteBtn: "Confirm removal",
  mcpsEnabledCount: (enabled, total) => `${enabled}/${total} enabled`,
  mcpsSecretSavedBadge: "Secret in vault",
  mcpsSecretEnvCount: (n) => `${n} secret env key(s) in vault`,
  mcpsFormAddTitle: "Add MCP server",
  mcpsFormEditTitle: (alias) => `Review MCP: ${alias}`,
  mcpsTransportLabel: "Transport",
  mcpsTransportStdio: "Local (stdio)",
  mcpsTransportStdioSub: "Local subprocess with clean env and Job/PGID cleanup.",
  mcpsTransportHttp: "Remote (Streamable HTTP)",
  mcpsTransportHttpSub: "HTTPS endpoint with Bearer / API Key auth in OS vault.",
  mcpsAliasLabel: "Alias (required prefix)",
  mcpsAliasPlaceholder: "e.g. github, postgres, docs",
  mcpsAliasPrefixHint: (alias) =>
    `Exposed as ${alias || "alias"}__<tool>. Reserved names and "__" are blocked.`,
  mcpsDisplayNameLabel: "Display name (optional)",
  mcpsDisplayNamePlaceholder: "e.g. Official GitHub MCP",
  mcpsStdioBanner:
    "Irreversible & unsandboxed warning (stdio): this process runs outside any sandbox with your user permissions, and DeskDoor cannot revert its actions.",
  mcpsStdioUacBanner:
    "DeskDoor is running elevated (UAC/root): local stdio MCPs are blocked until verified de-elevated spawn is available.",
  mcpsHttpBanner:
    "Remote actions are irreversible (Revert does not apply). Tools only (sampling rejected; resources and prompts disabled). Sessions with remote MCPs force approval on shell_exec/fs_write.",
  mcpsCmdLabel: "Executable command",
  mcpsCmdPlaceholder: "e.g. npx, node, python, or absolute path",
  mcpsArgsLabel: "Arguments (one per line)",
  mcpsArgsPlaceholder: "-y\n@modelcontextprotocol/server-github",
  mcpsCwdLabel: "Process working directory (optional)",
  mcpsCwdPlaceholder: "empty = default",
  mcpsPlainEnvLabel: "Plain environment variables (KEY=value, one per line)",
  mcpsPlainEnvHint:
    "Starts from a minimal clean environment (never inherits unrelated host secrets).",
  mcpsSecretEnvLabel: "Secret environment variables (OS vault -> RAM)",
  mcpsSecretEnvHint:
    "Values never enter upstreams.json, frontend, stream, or logs.",
  mcpsSecretKeyPlaceholder: "VAR_NAME (e.g. GITHUB_TOKEN)",
  mcpsSecretValPlaceholder: "secret value (vault only)",
  mcpsAddVarBtn: "Add secret",
  mcpsRemoveBtn: "Remove",
  mcpsUrlLabel: "Streamable HTTP URL",
  mcpsUrlPlaceholder: "https://mcp.example.com/mcp",
  mcpsAuthToggleLabel:
    "Remote authentication (v1: Bearer / API Key — single header/prefix/secret tuple)",
  mcpsAuthPresetBearer: "Bearer",
  mcpsAuthPresetApiKey: "API Key",
  mcpsAuthHeaderLabel: "HTTP Header",
  mcpsAuthPrefixLabel: "Prefix (optional)",
  mcpsAuthSecretLabel: "Secret (OS vault)",
  mcpsAuthSecretKeepPlaceholder:
    "Secret saved in vault — enter only to replace",
  mcpsAuthSecretNewPlaceholder: "Paste token or API key (stored in vault only)",
  mcpsAuthClearBtn: "Clear secret",
  mcpsDiscoverBtn: "Discover tools & pin SHA-256",
  mcpsDiscoveringBtn: "Inspecting...",
  mcpsToolsHeading: "Tool permissions & SHA-256 pinning",
  mcpsToolsHint:
    "Default: approve everything. Unchecked tools do not appear in tools/list.",
  mcpsToolsEmpty:
    "No tools listed yet. Click Discover tools to inspect and pin SHA-256 hashes.",
  mcpsToolColName: "Tool (alias__name) · SHA-256",
  mcpsToolColEnabled: "Enable",
  mcpsToolColApproval: "Require approval",
  mcpsToolPinChangedBadge: "PIN CHANGED",
  mcpsSaveBtn: "Save MCP",
  mcpsSavingBtn: "Saving...",
};

export function detectLocale(): Locale {
  if (typeof navigator === "undefined") return "en";
  const raw = (navigator.languages?.[0] || navigator.language || "en").toLowerCase();
  return raw.startsWith("pt") ? "pt" : "en";
}

export function getMessages(locale: Locale): Messages {
  return locale === "pt" ? PT_MESSAGES : EN_MESSAGES;
}

export function formatIngressError(
  code: string,
  fallbackMessage: string,
  t: Messages
): string {
  if (code && Object.prototype.hasOwnProperty.call(t.ingressErrors, code)) {
    return t.ingressErrors[code as IngressErrorCode];
  }
  return fallbackMessage;
}
