import { useMemo, useState } from "react";
import type { Messages } from "../i18n";
import { sendCommand } from "../ipc/bridge";
import type {
  DiscoveredTool,
  InspectUpstreamResult,
  PinDriftPayload,
  UpstreamTransport,
  UpstreamView,
} from "../ipc/types";

interface DraftTool {
  name: string;
  exposed_name: string;
  description: string;
  input_schema: unknown;
  sha256: string;
  enabled: boolean;
  require_approval: boolean;
  changed?: boolean;
  diff?: string;
}

interface UpstreamsViewProps {
  t: Messages;
  backLabel: string;
  upstreams: UpstreamView[];
  pinDrifts: PinDriftPayload[];
  vaultBackend: string;
  vaultAvailable: boolean;
  vaultError: string;
  isElevated: boolean;
  onBack: () => void;
  onReapproveDrift: (drift: PinDriftPayload) => Promise<void>;
  reapprovingKey: string | null;
}

function IconArrowLeft() {
  return (
    <svg width="14" height="14" viewBox="0 0 16 16" fill="none" aria-hidden="true" className="dd-svg-icon">
      <path d="M13 8H3.5M7 4.25L3.25 8 7 11.75" stroke="currentColor" strokeWidth="1.5" strokeLinecap="square" />
    </svg>
  );
}

function IconPlug() {
  return (
    <svg width="14" height="14" viewBox="0 0 16 16" fill="none" aria-hidden="true" className="dd-svg-icon">
      <path d="M6 2.5v3M10 2.5v3M4 5.5h8v2a4 4 0 0 1-8 0v-2ZM8 11.5v2.5" stroke="currentColor" strokeWidth="1.4" strokeLinecap="square" />
    </svg>
  );
}

function parsePlainEnvLines(raw: string): Record<string, string> {
  const out: Record<string, string> = {};
  for (const line of raw.split("\n")) {
    const trimmed = line.trim();
    if (!trimmed || trimmed.startsWith("#")) continue;
    const eq = trimmed.indexOf("=");
    if (eq <= 0) continue;
    const key = trimmed.slice(0, eq).trim();
    const val = trimmed.slice(eq + 1);
    if (key) out[key] = val;
  }
  return out;
}

function formatPlainEnvLines(env?: Record<string, string>): string {
  if (!env) return "";
  return Object.entries(env)
    .sort(([a], [b]) => a.localeCompare(b))
    .map(([k, v]) => `${k}=${v}`)
    .join("\n");
}

function renderDiffLines(diff: string) {
  const lines = diff.replace(/\n$/, "").split("\n");
  return lines.map((line, i) => {
    let cls = "dd-code-line t-mono-sm dd-diff-ctx";
    if (line.startsWith("-") && !line.startsWith("---")) {
      cls = "dd-code-line t-mono-sm dd-diff-del";
    } else if (line.startsWith("+") && !line.startsWith("+++")) {
      cls = "dd-code-line t-mono-sm dd-diff-add";
    }
    return (
      <code key={i} className={cls}>
        {line}
      </code>
    );
  });
}

export function UpstreamsView({
  t,
  backLabel,
  upstreams,
  pinDrifts,
  vaultBackend,
  vaultAvailable,
  vaultError,
  isElevated,
  onBack,
  onReapproveDrift,
  reapprovingKey,
}: UpstreamsViewProps) {
  const [editing, setEditing] = useState<boolean>(false);
  const [editId, setEditId] = useState<string>("");
  const [transport, setTransport] = useState<UpstreamTransport>("stdio");
  const [alias, setAlias] = useState<string>("");
  const [displayName, setDisplayName] = useState<string>("");

  // Stdio form fields
  const [command, setCommand] = useState<string>("");
  const [argsText, setArgsText] = useState<string>("");
  const [cwd, setCwd] = useState<string>("");
  const [plainEnvText, setPlainEnvText] = useState<string>("");
  const [existingSecretKeys, setExistingSecretKeys] = useState<string[]>([]);
  const [pendingSecretEnv, setPendingSecretEnv] = useState<Record<string, string>>({});
  const [removedSecretKeys, setRemovedSecretKeys] = useState<string[]>([]);
  const [newSecretKey, setNewSecretKey] = useState<string>("");
  const [newSecretVal, setNewSecretVal] = useState<string>("");

  // HTTP form fields
  const [httpUrl, setHttpUrl] = useState<string>("");
  const [authEnabled, setAuthEnabled] = useState<boolean>(true);
  const [authHeader, setAuthHeader] = useState<string>("Authorization");
  const [authPrefix, setAuthPrefix] = useState<string>("Bearer ");
  const [authSecret, setAuthSecret] = useState<string>("");
  const [hasSavedAuthSecret, setHasSavedAuthSecret] = useState<boolean>(false);
  const [clearAuthSecret, setClearAuthSecret] = useState<boolean>(false);

  // Tools review & pinning
  const [draftTools, setDraftTools] = useState<DraftTool[]>([]);
  const [inspecting, setInspecting] = useState<boolean>(false);
  const [saving, setSaving] = useState<boolean>(false);
  const [formError, setFormError] = useState<string>("");
  const [confirmDeleteId, setConfirmDeleteId] = useState<string | null>(null);

  const visibleSecretKeys = useMemo(() => {
    const set = new Set<string>();
    for (const k of existingSecretKeys) {
      if (!removedSecretKeys.includes(k)) set.add(k);
    }
    for (const k of Object.keys(pendingSecretEnv)) {
      set.add(k);
    }
    return Array.from(set).sort();
  }, [existingSecretKeys, removedSecretKeys, pendingSecretEnv]);

  function openNewForm() {
    setEditing(true);
    setEditId("");
    setTransport("stdio");
    setAlias("");
    setDisplayName("");
    setCommand("");
    setArgsText("");
    setCwd("");
    setPlainEnvText("");
    setExistingSecretKeys([]);
    setPendingSecretEnv({});
    setRemovedSecretKeys([]);
    setNewSecretKey("");
    setNewSecretVal("");
    setHttpUrl("");
    setAuthEnabled(true);
    setAuthHeader("Authorization");
    setAuthPrefix("Bearer ");
    setAuthSecret("");
    setHasSavedAuthSecret(false);
    setClearAuthSecret(false);
    setDraftTools([]);
    setFormError("");
  }

  function openEditForm(u: UpstreamView) {
    setEditing(true);
    setEditId(u.id);
    setTransport(u.transport);
    setAlias(u.alias);
    setDisplayName(u.display_name ?? "");
    setCommand(u.stdio?.command ?? "");
    setArgsText((u.stdio?.args ?? []).join("\n"));
    setCwd(u.stdio?.cwd ?? "");
    setPlainEnvText(formatPlainEnvLines(u.stdio?.env));
    setExistingSecretKeys(u.stdio?.secret_env_keys ?? []);
    setPendingSecretEnv({});
    setRemovedSecretKeys([]);
    setNewSecretKey("");
    setNewSecretVal("");
    setHttpUrl(u.http?.url ?? "");
    setAuthEnabled(Boolean(u.http?.auth?.enabled));
    setAuthHeader(u.http?.auth?.header || "Authorization");
    setAuthPrefix(u.http?.auth?.prefix ?? "Bearer ");
    setAuthSecret("");
    setHasSavedAuthSecret(u.has_auth_secret);
    setClearAuthSecret(false);
    setDraftTools(
      (u.tools ?? []).map((tp) => ({
        name: tp.name,
        exposed_name: tp.exposed_name,
        description: tp.description,
        input_schema: tp.input_schema,
        sha256: tp.sha256,
        enabled: tp.enabled,
        require_approval: tp.require_approval,
      }))
    );
    setFormError("");
  }

  function addSecretEnvEntry() {
    const k = newSecretKey.trim();
    const v = newSecretVal;
    if (!k || !v) return;
    setPendingSecretEnv((prev) => ({ ...prev, [k]: v }));
    setRemovedSecretKeys((prev) => prev.filter((x) => x !== k));
    setNewSecretKey("");
    setNewSecretVal("");
  }

  function removeSecretEnvEntry(key: string) {
    setPendingSecretEnv((prev) => {
      const next = { ...prev };
      delete next[key];
      return next;
    });
    if (existingSecretKeys.includes(key)) {
      setRemovedSecretKeys((prev) => (prev.includes(key) ? prev : [...prev, key]));
    }
  }

  async function discoverTools() {
    setFormError("");
    setInspecting(true);
    try {
      const args = argsText
        .split("\n")
        .map((x) => x.trim())
        .filter(Boolean);
      const payload =
        transport === "stdio"
          ? {
              upstream_id: editId || undefined,
              alias: alias.trim(),
              transport: "stdio",
              stdio: {
                command: command.trim(),
                args,
                cwd: cwd.trim() || undefined,
                env: parsePlainEnvLines(plainEnvText),
                secret_env_keys: visibleSecretKeys,
              },
              secret_env_values:
                Object.keys(pendingSecretEnv).length > 0 ? pendingSecretEnv : undefined,
            }
          : {
              upstream_id: editId || undefined,
              alias: alias.trim(),
              transport: "http",
              http: {
                url: httpUrl.trim(),
                auth: {
                  enabled: authEnabled,
                  header: authHeader.trim(),
                  prefix: authPrefix,
                },
              },
              auth_secret: authSecret || undefined,
            };

      const res = await sendCommand<InspectUpstreamResult>("upstream.inspect", payload);
      const discovered: DiscoveredTool[] = res?.tools ?? [];
      setDraftTools(
        discovered.map((dt) => ({
          name: dt.name,
          exposed_name: dt.exposed_name,
          description: dt.description,
          input_schema: dt.input_schema,
          sha256: dt.sha256,
          enabled: dt.enabled,
          require_approval: dt.require_approval,
          changed: dt.changed,
          diff: dt.diff,
        }))
      );
    } catch (err) {
      setFormError(err instanceof Error ? err.message : String(err));
    } finally {
      setInspecting(false);
    }
  }

  async function saveUpstream() {
    setFormError("");
    setSaving(true);
    try {
      const args = argsText
        .split("\n")
        .map((x) => x.trim())
        .filter(Boolean);

      const payload = {
        id: editId || undefined,
        alias: alias.trim(),
        display_name: displayName.trim() || undefined,
        transport,
        stdio:
          transport === "stdio"
            ? {
                command: command.trim(),
                args,
                cwd: cwd.trim() || undefined,
                env: parsePlainEnvLines(plainEnvText),
                secret_env_keys: visibleSecretKeys,
              }
            : undefined,
        http:
          transport === "http"
            ? {
                url: httpUrl.trim(),
                auth: {
                  enabled: authEnabled,
                  header: authHeader.trim(),
                  prefix: authPrefix,
                },
              }
            : undefined,
        auth_secret: transport === "http" && authSecret ? authSecret : undefined,
        clear_auth_secret: transport === "http" ? clearAuthSecret : undefined,
        secret_env_values:
          transport === "stdio" && Object.keys(pendingSecretEnv).length > 0
            ? pendingSecretEnv
            : undefined,
        remove_secret_env_keys:
          transport === "stdio" && removedSecretKeys.length > 0
            ? removedSecretKeys
            : undefined,
        tools: draftTools.map((dt) => ({
          name: dt.name,
          description: dt.description,
          input_schema: dt.input_schema ?? { type: "object" },
          enabled: dt.enabled,
          require_approval: dt.require_approval,
        })),
      };

      await sendCommand("upstream.save", payload);
      // Limpa qualquer segredo da memória do formulário imediatamente.
      setAuthSecret("");
      setPendingSecretEnv({});
      setEditing(false);
    } catch (err) {
      setFormError(err instanceof Error ? err.message : String(err));
    } finally {
      setSaving(false);
    }
  }

  async function deleteUpstream(id: string) {
    setFormError("");
    try {
      await sendCommand("upstream.delete", { id });
      setConfirmDeleteId(null);
    } catch (err) {
      setFormError(err instanceof Error ? err.message : String(err));
    }
  }

  return (
    <main className="dd-mcps-main">
      <section aria-labelledby="mcps-title" className="dd-mcps-card">
        <header className="dd-settings-header">
          <div className="dd-mcps-head-left">
            <div className="dd-section-title-group">
              <IconPlug />
              <h1 id="mcps-title" className="t-headline-md">
                {t.mcpsTitle}
              </h1>
              <span className="dd-count-badge t-mono-sm tabular-nums">
                {upstreams.length}
              </span>
            </div>
            <span className="t-mono-sm dd-text-subtle">{t.mcpsSubtitle}</span>
          </div>

          <div className="dd-topbar-actions">
            <span
              className={`dd-vault-pill t-mono-sm ${
                vaultAvailable ? "is-ok" : "is-err"
              }`}
            >
              {t.mcpsVaultLabel(vaultBackend, vaultAvailable)}
            </span>

            {!editing && (
              <button
                type="button"
                className="dd-btn dd-btn-primary t-label-lg"
                onClick={openNewForm}
              >
                <span className="ms-icon" aria-hidden="true">
                  add
                </span>
                <span>{t.mcpsAddBtn}</span>
              </button>
            )}

            <button
              type="button"
              className="dd-btn dd-btn-high t-label-lg"
              onClick={() => {
                if (editing) {
                  setEditing(false);
                  setFormError("");
                } else {
                  onBack();
                }
              }}
            >
              <IconArrowLeft />
              <span>{editing ? t.cancel : backLabel}</span>
            </button>
          </div>
        </header>

        <div className="dd-settings-body">
          {!vaultAvailable && (
            <div role="alert" className="dd-l3-alert">
              <span className="ms-icon" aria-hidden="true">
                warning
              </span>
              <span className="t-body-sm">
                {t.mcpsVaultUnavailableAlert(vaultError || "indisponível")}
              </span>
            </div>
          )}

          {pinDrifts.length > 0 && !editing && (
            <div className="dd-drift-group">
              <div className="dd-row-between">
                <span className="t-label-sm uppercase tracking-wider dd-text-danger">
                  {t.pinDriftHeading} ({pinDrifts.length})
                </span>
                <span className="t-mono-sm dd-text-subtle">{t.pinDriftHint}</span>
              </div>
              {pinDrifts.map((drift) => {
                const key = `${drift.session_id}:${drift.upstream_id}:${drift.tool_name}`;
                return (
                  <article key={key} className="dd-drift-card">
                    <div className="dd-row-between">
                      <span className="t-body-sm">
                        {t.pinDriftDesc(drift.exposed_name, drift.upstream_alias)}
                      </span>
                      <button
                        type="button"
                        className="dd-btn dd-btn-primary t-label-sm dd-btn-shrink0"
                        disabled={reapprovingKey === key}
                        onClick={() => void onReapproveDrift(drift)}
                      >
                        {reapprovingKey === key
                          ? t.reapprovingPinBtn
                          : t.reapprovePinBtn}
                      </button>
                    </div>
                    <div className="dd-code-panel is-diff">
                      {renderDiffLines(drift.diff)}
                    </div>
                  </article>
                );
              })}
            </div>
          )}

          {!editing ? (
            <>
              <p className="t-body-sm dd-connect-desc">{t.mcpsCatalogNote}</p>

              {upstreams.length === 0 ? (
                <div className="dd-empty-box t-body-md">{t.mcpsEmpty}</div>
              ) : (
                <ul className="dd-upstream-list">
                  {upstreams.map((u) => {
                    const target =
                      u.transport === "stdio"
                        ? [u.stdio?.command, ...(u.stdio?.args ?? [])]
                            .filter(Boolean)
                            .join(" ")
                        : u.http?.url || "";
                    const secEnvCount = u.stdio?.secret_env_keys?.length ?? 0;

                    return (
                      <li key={u.id} className="dd-upstream-item">
                        <div className="dd-upstream-info">
                          <div className="dd-upstream-title-row">
                            <code className="dd-alias-badge t-mono-md">
                              {u.alias}__
                            </code>
                            {u.display_name && (
                              <span className="t-headline-sm">
                                {u.display_name}
                              </span>
                            )}
                            <span
                              className={`dd-kind-tag t-label-sm ${
                                u.transport === "http" ? "is-diff" : ""
                              }`}
                            >
                              {u.transport === "stdio"
                                ? t.mcpOriginStdioTag
                                : t.mcpOriginHttpTag}
                            </span>
                          </div>

                          <code className="t-mono-sm dd-upstream-target">
                            {target}
                          </code>

                          <div className="dd-upstream-meta t-mono-sm">
                            <span>
                              {t.mcpsEnabledCount(u.enabled_count, u.total_count)}
                            </span>
                            {u.transport === "http" && u.has_auth_secret && (
                              <span className="dd-text-online">
                                · {t.mcpsSecretSavedBadge}
                              </span>
                            )}
                            {u.transport === "stdio" && secEnvCount > 0 && (
                              <span className="dd-text-online">
                                · {t.mcpsSecretEnvCount(secEnvCount)}
                              </span>
                            )}
                          </div>
                        </div>

                        <div className="dd-upstream-actions">
                          <button
                            type="button"
                            className="dd-btn dd-btn-high t-label-sm"
                            onClick={() => openEditForm(u)}
                          >
                            {t.mcpsEditBtn}
                          </button>

                          {confirmDeleteId === u.id ? (
                            <button
                              type="button"
                              className="dd-btn dd-btn-danger-solid t-label-sm"
                              onClick={() => void deleteUpstream(u.id)}
                            >
                              {t.mcpsConfirmDeleteBtn}
                            </button>
                          ) : (
                            <button
                              type="button"
                              className="dd-btn dd-btn-danger-subtle t-label-sm"
                              onClick={() => setConfirmDeleteId(u.id)}
                            >
                              {t.mcpsDeleteBtn}
                            </button>
                          )}
                        </div>
                      </li>
                    );
                  })}
                </ul>
              )}
            </>
          ) : (
            <div className="dd-mcp-form">
              <div className="dd-row-between">
                <h2 className="t-headline-sm">
                  {editId ? t.mcpsFormEditTitle(alias) : t.mcpsFormAddTitle}
                </h2>
              </div>

              {/* Transporte */}
              <fieldset className="dd-fieldset">
                <legend className="t-label-sm uppercase tracking-wider dd-fieldset-legend">
                  {t.mcpsTransportLabel}
                </legend>
                <div className="dd-levels-grid">
                  <button
                    type="button"
                    disabled={Boolean(editId)}
                    className={`dd-level-card ${
                      transport === "stdio" ? "is-selected" : ""
                    }`}
                    onClick={() => setTransport("stdio")}
                  >
                    <div className="dd-row-between dd-full-width">
                      <span className="t-mono-md dd-text-on-surface">
                        {t.mcpsTransportStdio}
                      </span>
                      <span className="t-mono-sm">
                        {transport === "stdio" ? "[x]" : "[ ]"}
                      </span>
                    </div>
                    <span className="t-body-sm dd-text-muted">
                      {t.mcpsTransportStdioSub}
                    </span>
                  </button>

                  <button
                    type="button"
                    disabled={Boolean(editId)}
                    className={`dd-level-card ${
                      transport === "http" ? "is-selected" : ""
                    }`}
                    onClick={() => setTransport("http")}
                  >
                    <div className="dd-row-between dd-full-width">
                      <span className="t-mono-md dd-text-on-surface">
                        {t.mcpsTransportHttp}
                      </span>
                      <span className="t-mono-sm">
                        {transport === "http" ? "[x]" : "[ ]"}
                      </span>
                    </div>
                    <span className="t-body-sm dd-text-muted">
                      {t.mcpsTransportHttpSub}
                    </span>
                  </button>
                </div>
              </fieldset>

              {/* Aviso obrigatório: irreversível + sem sandbox em stdio */}
              {transport === "stdio" ? (
                <>
                  <div role="alert" className="dd-l3-alert">
                    <span className="ms-icon" aria-hidden="true">
                      warning
                    </span>
                    <span className="t-body-sm">{t.mcpsStdioBanner}</span>
                  </div>
                  {isElevated && (
                    <div role="alert" className="dd-l3-alert">
                      <span className="ms-icon" aria-hidden="true">
                        warning
                      </span>
                      <span className="t-body-sm">{t.mcpsStdioUacBanner}</span>
                    </div>
                  )}
                </>
              ) : (
                <div role="status" className="dd-warn-box">
                  <span className="ms-icon" aria-hidden="true">
                    warning
                  </span>
                  <span className="t-body-sm">{t.mcpsHttpBanner}</span>
                </div>
              )}

              {/* Alias + Display Name */}
              <div className="dd-two-col">
                <div className="dd-field">
                  <label
                    htmlFor="mcp-alias"
                    className="t-label-sm uppercase tracking-wider"
                  >
                    {t.mcpsAliasLabel}
                  </label>
                  <input
                    id="mcp-alias"
                    type="text"
                    placeholder={t.mcpsAliasPlaceholder}
                    className="dd-input t-mono-md"
                    value={alias}
                    onChange={(e) => setAlias(e.target.value.toLowerCase())}
                  />
                  <span className="t-mono-sm dd-text-subtle">
                    {t.mcpsAliasPrefixHint(alias.trim())}
                  </span>
                </div>

                <div className="dd-field">
                  <label
                    htmlFor="mcp-display"
                    className="t-label-sm uppercase tracking-wider"
                  >
                    {t.mcpsDisplayNameLabel}
                  </label>
                  <input
                    id="mcp-display"
                    type="text"
                    placeholder={t.mcpsDisplayNamePlaceholder}
                    className="dd-input t-body-md"
                    value={displayName}
                    onChange={(e) => setDisplayName(e.target.value)}
                  />
                </div>
              </div>

              {transport === "stdio" ? (
                <>
                  <div className="dd-two-col">
                    <div className="dd-field">
                      <label
                        htmlFor="mcp-cmd"
                        className="t-label-sm uppercase tracking-wider"
                      >
                        {t.mcpsCmdLabel}
                      </label>
                      <input
                        id="mcp-cmd"
                        type="text"
                        placeholder={t.mcpsCmdPlaceholder}
                        className="dd-input t-mono-md"
                        value={command}
                        onChange={(e) => setCommand(e.target.value)}
                      />
                    </div>

                    <div className="dd-field">
                      <label
                        htmlFor="mcp-cwd"
                        className="t-label-sm uppercase tracking-wider"
                      >
                        {t.mcpsCwdLabel}
                      </label>
                      <input
                        id="mcp-cwd"
                        type="text"
                        placeholder={t.mcpsCwdPlaceholder}
                        className="dd-input t-mono-md"
                        value={cwd}
                        onChange={(e) => setCwd(e.target.value)}
                      />
                    </div>
                  </div>

                  <div className="dd-two-col">
                    <div className="dd-field">
                      <label
                        htmlFor="mcp-args"
                        className="t-label-sm uppercase tracking-wider"
                      >
                        {t.mcpsArgsLabel}
                      </label>
                      <textarea
                        id="mcp-args"
                        rows={3}
                        placeholder={t.mcpsArgsPlaceholder}
                        className="dd-input dd-textarea t-mono-sm"
                        value={argsText}
                        onChange={(e) => setArgsText(e.target.value)}
                      />
                    </div>

                    <div className="dd-field">
                      <label
                        htmlFor="mcp-plain-env"
                        className="t-label-sm uppercase tracking-wider"
                      >
                        {t.mcpsPlainEnvLabel}
                      </label>
                      <textarea
                        id="mcp-plain-env"
                        rows={3}
                        placeholder="LOG_LEVEL=info"
                        className="dd-input dd-textarea t-mono-sm"
                        value={plainEnvText}
                        onChange={(e) => setPlainEnvText(e.target.value)}
                      />
                      <span className="t-body-sm dd-text-subtle">
                        {t.mcpsPlainEnvHint}
                      </span>
                    </div>
                  </div>

                  {/* Variáveis secretas no cofre */}
                  <div className="dd-vault-box">
                    <div className="dd-row-between">
                      <span className="t-label-sm uppercase tracking-wider">
                        {t.mcpsSecretEnvLabel}
                      </span>
                      <span className="t-mono-sm dd-text-subtle">
                        {t.mcpsSecretEnvHint}
                      </span>
                    </div>

                    {visibleSecretKeys.length > 0 && (
                      <ul className="dd-secret-key-list">
                        {visibleSecretKeys.map((k) => (
                          <li key={k} className="dd-secret-key-row">
                            <code className="t-mono-sm">{k}</code>
                            <div className="dd-topbar-actions">
                              <span className="t-mono-sm dd-text-online">
                                {t.mcpsSecretSavedBadge}
                              </span>
                              <button
                                type="button"
                                className="dd-btn-close-session t-label-sm"
                                onClick={() => removeSecretEnvEntry(k)}
                              >
                                {t.mcpsRemoveBtn}
                              </button>
                            </div>
                          </li>
                        ))}
                      </ul>
                    )}

                    <div className="dd-input-row">
                      <input
                        type="text"
                        placeholder={t.mcpsSecretKeyPlaceholder}
                        className="dd-input t-mono-sm"
                        value={newSecretKey}
                        onChange={(e) => setNewSecretKey(e.target.value)}
                      />
                      <input
                        type="password"
                        placeholder={t.mcpsSecretValPlaceholder}
                        className="dd-input t-mono-sm"
                        value={newSecretVal}
                        onChange={(e) => setNewSecretVal(e.target.value)}
                      />
                      <button
                        type="button"
                        className="dd-btn dd-btn-high dd-btn-shrink0 t-label-sm"
                        disabled={!newSecretKey.trim() || !newSecretVal}
                        onClick={addSecretEnvEntry}
                      >
                        {t.mcpsAddVarBtn}
                      </button>
                    </div>
                  </div>
                </>
              ) : (
                <>
                  <div className="dd-field">
                    <label
                      htmlFor="mcp-http-url"
                      className="t-label-sm uppercase tracking-wider"
                    >
                      {t.mcpsUrlLabel}
                    </label>
                    <input
                      id="mcp-http-url"
                      type="url"
                      placeholder={t.mcpsUrlPlaceholder}
                      className="dd-input t-mono-md"
                      value={httpUrl}
                      onChange={(e) => setHttpUrl(e.target.value)}
                    />
                  </div>

                  <div className="dd-vault-box">
                    <label className="dd-lock-box">
                      <span className="t-label-sm">{t.mcpsAuthToggleLabel}</span>
                      <input
                        type="checkbox"
                        className="dd-checkbox"
                        checked={authEnabled}
                        onChange={(e) => setAuthEnabled(e.target.checked)}
                      />
                    </label>

                    {authEnabled && (
                      <>
                        <div className="dd-topbar-actions">
                          <button
                            type="button"
                            className="dd-btn dd-btn-high t-label-sm"
                            onClick={() => {
                              setAuthHeader("Authorization");
                              setAuthPrefix("Bearer ");
                            }}
                          >
                            {t.mcpsAuthPresetBearer}
                          </button>
                          <button
                            type="button"
                            className="dd-btn dd-btn-high t-label-sm"
                            onClick={() => {
                              setAuthHeader("X-API-Key");
                              setAuthPrefix("");
                            }}
                          >
                            {t.mcpsAuthPresetApiKey}
                          </button>
                          {hasSavedAuthSecret && !clearAuthSecret && (
                            <span className="t-mono-sm dd-text-online">
                              {t.mcpsSecretSavedBadge}
                            </span>
                          )}
                        </div>

                        <div className="dd-two-col">
                          <div className="dd-field">
                            <label
                              htmlFor="mcp-auth-hdr"
                              className="t-label-sm uppercase tracking-wider"
                            >
                              {t.mcpsAuthHeaderLabel}
                            </label>
                            <input
                              id="mcp-auth-hdr"
                              type="text"
                              className="dd-input t-mono-md"
                              value={authHeader}
                              onChange={(e) => setAuthHeader(e.target.value)}
                            />
                          </div>
                          <div className="dd-field">
                            <label
                              htmlFor="mcp-auth-pfx"
                              className="t-label-sm uppercase tracking-wider"
                            >
                              {t.mcpsAuthPrefixLabel}
                            </label>
                            <input
                              id="mcp-auth-pfx"
                              type="text"
                              className="dd-input t-mono-md"
                              value={authPrefix}
                              onChange={(e) => setAuthPrefix(e.target.value)}
                            />
                          </div>
                        </div>

                        <div className="dd-field">
                          <label
                            htmlFor="mcp-auth-sec"
                            className="t-label-sm uppercase tracking-wider"
                          >
                            {t.mcpsAuthSecretLabel}
                          </label>
                          <div className="dd-input-row">
                            <input
                              id="mcp-auth-sec"
                              type="password"
                              placeholder={
                                hasSavedAuthSecret && !clearAuthSecret
                                  ? t.mcpsAuthSecretKeepPlaceholder
                                  : t.mcpsAuthSecretNewPlaceholder
                              }
                              className="dd-input t-mono-md"
                              value={authSecret}
                              onChange={(e) => {
                                setAuthSecret(e.target.value);
                                setClearAuthSecret(false);
                              }}
                            />
                            {hasSavedAuthSecret && !clearAuthSecret && (
                              <button
                                type="button"
                                className="dd-btn dd-btn-danger-subtle dd-btn-shrink0 t-label-sm"
                                onClick={() => {
                                  setClearAuthSecret(true);
                                  setAuthSecret("");
                                }}
                              >
                                {t.mcpsAuthClearBtn}
                              </button>
                            )}
                          </div>
                        </div>
                      </>
                    )}
                  </div>
                </>
              )}

              {/* Revisão de ferramentas & Pin SHA-256 */}
              <div className="dd-tools-review-box">
                <div className="dd-row-between">
                  <div>
                    <h3 className="t-label-sm uppercase tracking-wider">
                      {t.mcpsToolsHeading}
                    </h3>
                    <span className="t-body-sm dd-text-subtle">
                      {t.mcpsToolsHint}
                    </span>
                  </div>
                  <button
                    type="button"
                    className="dd-btn dd-btn-high t-label-sm dd-btn-shrink0"
                    disabled={
                      inspecting ||
                      !alias.trim() ||
                      (transport === "stdio" ? !command.trim() || isElevated : !httpUrl.trim())
                    }
                    onClick={() => void discoverTools()}
                  >
                    {inspecting ? t.mcpsDiscoveringBtn : t.mcpsDiscoverBtn}
                  </button>
                </div>

                {draftTools.length === 0 ? (
                  <div className="dd-empty-box t-body-sm">
                    {t.mcpsToolsEmpty}
                  </div>
                ) : (
                  <div className="dd-tools-table">
                    <div className="dd-tools-head t-label-sm uppercase">
                      <span>{t.mcpsToolColName}</span>
                      <span>{t.mcpsToolColEnabled}</span>
                      <span>{t.mcpsToolColApproval}</span>
                    </div>
                    {draftTools.map((tool, idx) => (
                      <div key={tool.name} className="dd-tool-row-wrap">
                        <div className="dd-tool-row">
                          <div className="dd-tool-meta">
                            <div className="dd-stream-top">
                              <code className="t-mono-md dd-text-on-surface">
                                {alias.trim() || "alias"}__{tool.name}
                              </code>
                              {tool.changed && (
                                <span className="dd-kind-tag is-outside t-label-sm">
                                  {t.mcpsToolPinChangedBadge}
                                </span>
                              )}
                            </div>
                            <span className="t-body-sm dd-text-muted">
                              {tool.description}
                            </span>
                            <code className="t-mono-sm dd-text-subtle">
                              sha256: {tool.sha256.slice(0, 16)}…
                            </code>
                          </div>

                          <label className="dd-tool-check">
                            <input
                              type="checkbox"
                              className="dd-checkbox"
                              checked={tool.enabled}
                              onChange={(e) => {
                                const checked = e.target.checked;
                                setDraftTools((prev) =>
                                  prev.map((item, i) =>
                                    i === idx ? { ...item, enabled: checked } : item
                                  )
                                );
                              }}
                            />
                          </label>

                          <label className="dd-tool-check">
                            <input
                              type="checkbox"
                              className="dd-checkbox"
                              checked={tool.require_approval}
                              disabled={!tool.enabled}
                              onChange={(e) => {
                                const checked = e.target.checked;
                                setDraftTools((prev) =>
                                  prev.map((item, i) =>
                                    i === idx
                                      ? { ...item, require_approval: checked }
                                      : item
                                  )
                                );
                              }}
                            />
                          </label>
                        </div>

                        {tool.changed && tool.diff && (
                          <div className="dd-code-panel is-diff">
                            {renderDiffLines(tool.diff)}
                          </div>
                        )}
                      </div>
                    ))}
                  </div>
                )}
              </div>

              {formError && (
                <div role="alert" className="dd-l3-alert">
                  <span className="ms-icon" aria-hidden="true">
                    warning
                  </span>
                  <span className="t-body-sm">{formError}</span>
                </div>
              )}

              <div className="dd-node-confirm-actions">
                <button
                  type="button"
                  className="dd-btn t-label-lg"
                  disabled={saving}
                  onClick={() => {
                    setEditing(false);
                    setFormError("");
                  }}
                >
                  {t.cancel}
                </button>
                <button
                  type="button"
                  className="dd-btn dd-btn-primary t-label-lg"
                  disabled={saving || !alias.trim()}
                  onClick={() => void saveUpstream()}
                >
                  {saving ? t.mcpsSavingBtn : t.mcpsSaveBtn}
                </button>
              </div>
            </div>
          )}
        </div>
      </section>
    </main>
  );
}
