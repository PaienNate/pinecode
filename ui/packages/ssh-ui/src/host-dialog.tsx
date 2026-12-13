import { createMemo, createSignal, For, Show } from "solid-js"
import { Portal } from "solid-js/web"
import IconCheckCircle2 from "~icons/lucide/check-circle-2"
import IconKeyRound from "~icons/lucide/key-round"
import IconLoader2 from "~icons/lucide/loader-2"
import IconLock from "~icons/lucide/lock"
import IconTerminal from "~icons/lucide/terminal"
import IconUpload from "~icons/lucide/upload"
import IconX from "~icons/lucide/x"
import IconXCircle from "~icons/lucide/x-circle"
import { errorMessage } from "./format"
import { type SSHLabels } from "./labels"
import {
  type SSHAIPolicy,
  type SSHAuthType,
  type SSHFolder,
  type SSHHost,
  type SSHHostUpsert,
  type SSHProxyType,
  type SSHTestResult,
} from "./types"

type HostDialogProps = {
  host?: SSHHost
  /** When set, pre-fills from this host but creates a new host (mobaxtauri Duplicate flow). */
  duplicateSource?: SSHHost
  defaultFolderId?: string
  folders: SSHFolder[]
  allHosts: SSHHost[]
  labels: SSHLabels
  onTest: (input: { hostId?: string; draft: SSHHostUpsert }) => Promise<SSHTestResult>
  onSave: (hostId: string | undefined, input: SSHHostUpsert, connectAfter: boolean) => Promise<void>
  onClose: () => void
}

export function HostDialog(props: HostDialogProps) {
  const isDuplicate = () => Boolean(props.duplicateSource)
  const existing = () => (isDuplicate() ? undefined : props.host)
  const seed = () => props.duplicateSource ?? props.host

  const [name, setName] = createSignal(
    isDuplicate() && seed()?.name ? `${seed()!.name} (copy)` : (seed()?.name ?? ""),
  )
  const [folderId, setFolderId] = createSignal(seed()?.folderId ?? props.defaultFolderId ?? "")
  const [host, setHost] = createSignal(seed()?.host ?? "")
  const [port, setPort] = createSignal(String(seed()?.port ?? 22))
  const [username, setUsername] = createSignal(seed()?.username ?? "root")
  const [authType, setAuthType] = createSignal<SSHAuthType>(seed()?.authType ?? "password")
  const [password, setPassword] = createSignal("")
  const [clearPassword, setClearPassword] = createSignal(false)
  const [privateKey, setPrivateKey] = createSignal("")
  const [clearPrivateKey, setClearPrivateKey] = createSignal(false)
  const [passphrase, setPassphrase] = createSignal("")
  const [clearPassphrase, setClearPassphrase] = createSignal(false)
  const [proxyType, setProxyType] = createSignal<SSHProxyType>(seed()?.proxyType ?? "none")
  const [proxyHost, setProxyHost] = createSignal(seed()?.proxyHost ?? "")
  const [proxyPort, setProxyPort] = createSignal(seed()?.proxyPort ? String(seed()?.proxyPort) : "")
  const [proxyUser, setProxyUser] = createSignal(seed()?.proxyUser ?? "")
  const [proxyPass, setProxyPass] = createSignal("")
  const [clearProxyPass, setClearProxyPass] = createSignal(false)
  const [jumpHostId, setJumpHostId] = createSignal(seed()?.jumpHostId ?? "")
  const [aiPolicy, setAiPolicy] = createSignal<SSHAIPolicy>(seed()?.aiPolicy ?? "ask-write")
  const [note, setNote] = createSignal(seed()?.note ?? "")
  const [resetHostKey, setResetHostKey] = createSignal(false)

  const [testing, setTesting] = createSignal(false)
  const [testResult, setTestResult] = createSignal<SSHTestResult | undefined>(undefined)
  const [saving, setSaving] = createSignal(false)
  const [error, setError] = createSignal("")

  let keyFileInput: HTMLInputElement | undefined

  const folderOptions = createMemo(() => {
    const byParent = new Map<string, SSHFolder[]>()
    for (const f of props.folders) {
      const pid = f.parentId || ""
      const list = byParent.get(pid)
      if (list) list.push(f)
      else byParent.set(pid, [f])
    }
    const out: { id: string; label: string }[] = []
    const walk = (pid: string, depth: number) => {
      for (const f of byParent.get(pid) ?? []) {
        out.push({ id: f.id, label: `${"— ".repeat(depth)}${f.name}` })
        walk(f.id, depth + 1)
      }
    }
    walk("", 0)
    return out
  })

  const jumpHostCandidates = createMemo(() => props.allHosts.filter((h) => h.id !== existing()?.id))

  const dialogTitle = () => {
    if (isDuplicate()) return props.labels.duplicateHostTitle
    if (existing()) return props.labels.editHostTitle
    return props.labels.addHostTitle
  }

  const buildPayload = (): SSHHostUpsert => {
    const parsedPort = Number.parseInt(port(), 10)
    const parsedProxyPort = Number.parseInt(proxyPort(), 10)
    return {
      folderId: folderId(),
      name: name().trim() || `${username().trim() || "root"}@${host().trim()}`,
      host: host().trim(),
      port: Number.isFinite(parsedPort) && parsedPort > 0 ? parsedPort : 22,
      username: username().trim() || "root",
      authType: authType(),
      password: password() || undefined,
      clearPassword: clearPassword() || undefined,
      privateKey: privateKey() || undefined,
      clearPrivateKey: clearPrivateKey() || undefined,
      passphrase: passphrase() || undefined,
      clearPassphrase: clearPassphrase() || undefined,
      proxyType: proxyType(),
      proxyHost: proxyHost().trim() || undefined,
      proxyPort: Number.isFinite(parsedProxyPort) && parsedProxyPort > 0 ? parsedProxyPort : undefined,
      proxyUser: proxyUser().trim() || undefined,
      proxyPass: proxyPass() || undefined,
      clearProxyPass: clearProxyPass() || undefined,
      jumpHostId: proxyType() === "jump" ? jumpHostId() : undefined,
      aiPolicy: aiPolicy(),
      note: note().trim(),
      resetHostKey: resetHostKey() || undefined,
    }
  }

  const handleLoadKeyFile = async (file: File | undefined) => {
    if (!file) return
    const text = await file.text()
    setPrivateKey(text)
    setClearPrivateKey(false)
  }

  const handleTest = async () => {
    if (!host().trim()) {
      setError(`${props.labels.hostname} is required`)
      return
    }
    setError("")
    setTesting(true)
    setTestResult(undefined)
    try {
      const res = await props.onTest({ hostId: existing()?.id, draft: buildPayload() })
      setTestResult(res)
    } catch (err) {
      setTestResult({ ok: false, latencyMs: 0, error: errorMessage(err) })
    } finally {
      setTesting(false)
    }
  }

  const doSave = async (connectAfter: boolean) => {
    if (!host().trim()) {
      setError(`${props.labels.hostname} is required`)
      return
    }
    setError("")
    setSaving(true)
    try {
      await props.onSave(existing()?.id, buildPayload(), connectAfter)
      props.onClose()
    } catch (err) {
      setError(errorMessage(err))
    } finally {
      setSaving(false)
    }
  }

  const handleSubmit = (e: Event) => {
    e.preventDefault()
    void doSave(!existing() && !isDuplicate())
  }

  const inputCls =
    "w-full rounded border border-border-weak-base bg-v2-background-bg-deep px-2.5 py-1.5 text-xs text-v2-text-text-strong placeholder:text-v2-text-text-muted focus:border-border-strong-base focus:outline-none"
  const labelCls = "block text-[11px] font-medium text-v2-text-text-muted mb-1"

  return (
    <Portal>
      <div
        class="fixed inset-0 z-[70] flex items-center justify-center p-4 backdrop-blur-[2px]"
        style={{ "background-color": "var(--ssh-backdrop)" }}
        onClick={(e) => {
          if (e.target === e.currentTarget && !saving()) props.onClose()
        }}
      >
      <form
        class="flex max-h-[90vh] w-full max-w-xl flex-col overflow-hidden rounded-lg border border-border-weak-base bg-v2-background-bg-base shadow-2xl"
        onSubmit={handleSubmit}
      >
        <div class="flex items-center justify-between border-b border-border-weak-base px-4 py-3">
          <h2 class="text-sm font-semibold text-v2-text-text-strong">{dialogTitle()}</h2>
          <button
            type="button"
            class="rounded p-1 text-v2-text-text-muted hover:bg-surface-base-hover hover:text-v2-text-text-strong"
            onClick={() => props.onClose()}
          >
            <IconX class="size-4" />
          </button>
        </div>

        <div class="min-h-0 flex-1 space-y-4 overflow-y-auto px-4 py-3">
          <Show when={error()}>
            <div
              class="rounded border px-3 py-2 text-xs"
              style={{
                "border-color": "var(--ssh-danger-border)",
                "background-color": "var(--ssh-danger-soft)",
                color: "var(--ssh-danger)",
              }}
            >
              {error()}
            </div>
          </Show>

          {/* Primary connection target first (MobaXterm style) */}
          <div class="grid grid-cols-12 gap-2.5">
            <div class="col-span-6">
              <label class={labelCls}>{props.labels.hostname} *</label>
              <input
                type="text"
                required
                autofocus
                class={inputCls}
                value={host()}
                placeholder="192.168.1.10"
                onInput={(e) => setHost(e.currentTarget.value)}
              />
            </div>
            <div class="col-span-4">
              <label class={labelCls}>{props.labels.username}</label>
              <input
                type="text"
                class={inputCls}
                value={username()}
                placeholder="root"
                onInput={(e) => setUsername(e.currentTarget.value)}
              />
            </div>
            <div class="col-span-2">
              <label class={labelCls}>{props.labels.port}</label>
              <input
                type="number"
                min={1}
                max={65535}
                class={inputCls}
                value={port()}
                onInput={(e) => setPort(e.currentTarget.value)}
              />
            </div>
          </div>

          <div class="grid grid-cols-1 gap-3 sm:grid-cols-2">
            <div>
              <label class={labelCls}>{props.labels.displayName}</label>
              <input
                type="text"
                class={inputCls}
                value={name()}
                placeholder="prod-api-01"
                onInput={(e) => setName(e.currentTarget.value)}
              />
            </div>
            <div>
              <label class={labelCls}>{props.labels.folder}</label>
              <select class={inputCls} value={folderId()} onChange={(e) => setFolderId(e.currentTarget.value)}>
                <option value="">{props.labels.rootFolder}</option>
                <For each={folderOptions()}>{(opt) => <option value={opt.id}>{opt.label}</option>}</For>
              </select>
            </div>
          </div>

          {/* Authentication */}
          <div class="rounded border border-border-weak-base p-3 space-y-3">
            <div class="flex items-center justify-between">
              <span class="text-xs font-medium text-v2-text-text-strong">{props.labels.authSection}</span>
              <div class="inline-flex rounded border border-border-weak-base bg-v2-background-bg-deep p-0.5 text-[11px]">
                <button
                  type="button"
                  class="flex items-center gap-1 rounded px-2 py-0.5 transition-colors"
                  classList={{
                    "bg-surface-base-active text-v2-text-text-strong font-medium": authType() === "password",
                    "text-v2-text-text-muted hover:text-v2-text-text-base": authType() !== "password",
                  }}
                  onClick={() => setAuthType("password")}
                >
                  <IconLock class="size-3" />
                  {props.labels.authPassword}
                </button>
                <button
                  type="button"
                  class="flex items-center gap-1 rounded px-2 py-0.5 transition-colors"
                  classList={{
                    "bg-surface-base-active text-v2-text-text-strong font-medium": authType() === "key",
                    "text-v2-text-text-muted hover:text-v2-text-text-base": authType() !== "key",
                  }}
                  onClick={() => setAuthType("key")}
                >
                  <IconKeyRound class="size-3" />
                  {props.labels.authPrivateKey}
                </button>
              </div>
            </div>

            <Show when={authType() === "password"}>
              <div>
                <div class="mb-1 flex items-center justify-between">
                  <label class="text-[11px] font-medium text-v2-text-text-muted">{props.labels.password}</label>
                  <Show when={existing()?.hasPassword}>
                    <label class="flex items-center gap-1 text-[11px] text-v2-text-text-muted cursor-pointer">
                      <input
                        type="checkbox"
                        checked={clearPassword()}
                        onChange={(e) => setClearPassword(e.currentTarget.checked)}
                      />
                      {props.labels.clearSaved}
                    </label>
                  </Show>
                </div>
                <input
                  type="password"
                  class={inputCls}
                  value={password()}
                  placeholder={existing()?.hasPassword ? props.labels.passwordSavedPlaceholder : "••••••••"}
                  onInput={(e) => {
                    setPassword(e.currentTarget.value)
                    if (e.currentTarget.value) setClearPassword(false)
                  }}
                />
              </div>
            </Show>

            <Show when={authType() === "key"}>
              <div class="space-y-2.5">
                <div>
                  <div class="mb-1 flex items-center justify-between">
                    <label class="text-[11px] font-medium text-v2-text-text-muted">{props.labels.privateKey}</label>
                    <div class="flex items-center gap-2">
                      <Show when={existing()?.hasPrivateKey}>
                        <label class="flex items-center gap-1 text-[11px] text-v2-text-text-muted cursor-pointer">
                          <input
                            type="checkbox"
                            checked={clearPrivateKey()}
                            onChange={(e) => setClearPrivateKey(e.currentTarget.checked)}
                          />
                          {props.labels.clearSaved}
                        </label>
                      </Show>
                      <button
                        type="button"
                        class="inline-flex items-center gap-1 rounded border border-border-weak-base px-1.5 py-0.5 text-[11px] text-v2-text-text-base hover:bg-surface-base-hover"
                        onClick={() => keyFileInput?.click()}
                      >
                        <IconUpload class="size-3" />
                        {props.labels.loadKeyFile}
                      </button>
                      <input
                        ref={keyFileInput}
                        type="file"
                        class="hidden"
                        onChange={(e) => void handleLoadKeyFile(e.currentTarget.files?.[0])}
                      />
                    </div>
                  </div>
                  <textarea
                    rows={4}
                    class={`${inputCls} font-mono text-[11px]`}
                    value={privateKey()}
                    placeholder={
                      existing()?.hasPrivateKey
                        ? props.labels.privateKeySavedPlaceholder
                        : "-----BEGIN OPENSSH PRIVATE KEY-----\n..."
                    }
                    onInput={(e) => {
                      setPrivateKey(e.currentTarget.value)
                      if (e.currentTarget.value) setClearPrivateKey(false)
                    }}
                  />
                </div>
                <div>
                  <div class="mb-1 flex items-center justify-between">
                    <label class="text-[11px] font-medium text-v2-text-text-muted">{props.labels.passphrase}</label>
                    <Show when={existing()?.hasPassphrase}>
                      <label class="flex items-center gap-1 text-[11px] text-v2-text-text-muted cursor-pointer">
                        <input
                          type="checkbox"
                          checked={clearPassphrase()}
                          onChange={(e) => setClearPassphrase(e.currentTarget.checked)}
                        />
                        {props.labels.clearSaved}
                      </label>
                    </Show>
                  </div>
                  <input
                    type="password"
                    class={inputCls}
                    value={passphrase()}
                    placeholder={existing()?.hasPassphrase ? props.labels.passphraseSavedPlaceholder : ""}
                    onInput={(e) => {
                      setPassphrase(e.currentTarget.value)
                      if (e.currentTarget.value) setClearPassphrase(false)
                    }}
                  />
                </div>
              </div>
            </Show>
          </div>

          {/* Proxy / Jump Host + AI Policy */}
          <div class="rounded border border-border-weak-base p-3 space-y-2.5">
            <div class="grid grid-cols-1 gap-2.5 sm:grid-cols-2">
              <div>
                <label class={labelCls}>{props.labels.proxySection}</label>
                <select
                  class={inputCls}
                  value={proxyType()}
                  onChange={(e) => setProxyType(e.currentTarget.value as SSHProxyType)}
                >
                  <option value="none">{props.labels.proxyNone}</option>
                  <option value="socks5">{props.labels.proxySocks5}</option>
                  <option value="http">{props.labels.proxyHttp}</option>
                  <option value="jump">{props.labels.proxyJump}</option>
                </select>
              </div>
              <div>
                <label class={labelCls}>{props.labels.aiPolicy}</label>
                <select
                  class={inputCls}
                  value={aiPolicy()}
                  onChange={(e) => setAiPolicy(e.currentTarget.value as SSHAIPolicy)}
                >
                  <option value="ask-write">{props.labels.aiPolicyAskWrite}</option>
                  <option value="readonly">{props.labels.aiPolicyReadOnly}</option>
                  <option value="allow-all">{props.labels.aiPolicyAllowAll}</option>
                  <option value="deny">{props.labels.aiPolicyDeny}</option>
                </select>
              </div>
            </div>

            <Show when={proxyType() === "socks5" || proxyType() === "http"}>
              <div class="grid grid-cols-12 gap-2">
                <div class="col-span-8">
                  <label class={labelCls}>{props.labels.proxyHost}</label>
                  <input
                    type="text"
                    class={inputCls}
                    value={proxyHost()}
                    placeholder="127.0.0.1"
                    onInput={(e) => setProxyHost(e.currentTarget.value)}
                  />
                </div>
                <div class="col-span-4">
                  <label class={labelCls}>{props.labels.proxyPort}</label>
                  <input
                    type="number"
                    class={inputCls}
                    value={proxyPort()}
                    placeholder={proxyType() === "socks5" ? "1080" : "8080"}
                    onInput={(e) => setProxyPort(e.currentTarget.value)}
                  />
                </div>
                <div class="col-span-6">
                  <label class={labelCls}>{props.labels.proxyUser}</label>
                  <input
                    type="text"
                    class={inputCls}
                    value={proxyUser()}
                    onInput={(e) => setProxyUser(e.currentTarget.value)}
                  />
                </div>
                <div class="col-span-6">
                  <div class="mb-1 flex items-center justify-between">
                    <label class="text-[11px] font-medium text-v2-text-text-muted">{props.labels.proxyPass}</label>
                    <Show when={existing()?.hasProxyPass}>
                      <label class="flex items-center gap-1 text-[10px] text-v2-text-text-muted cursor-pointer">
                        <input
                          type="checkbox"
                          checked={clearProxyPass()}
                          onChange={(e) => setClearProxyPass(e.currentTarget.checked)}
                        />
                        {props.labels.clearSaved}
                      </label>
                    </Show>
                  </div>
                  <input
                    type="password"
                    class={inputCls}
                    value={proxyPass()}
                    placeholder={existing()?.hasProxyPass ? props.labels.passwordSavedPlaceholder : ""}
                    onInput={(e) => {
                      setProxyPass(e.currentTarget.value)
                      if (e.currentTarget.value) setClearProxyPass(false)
                    }}
                  />
                </div>
              </div>
            </Show>

            <Show when={proxyType() === "jump"}>
              <div>
                <label class={labelCls}>{props.labels.jumpHost}</label>
                <select class={inputCls} value={jumpHostId()} onChange={(e) => setJumpHostId(e.currentTarget.value)}>
                  <option value="">{props.labels.selectJumpHost}</option>
                  <For each={jumpHostCandidates()}>
                    {(h) => (
                      <option value={h.id}>
                        {h.name} ({h.username}@{h.host}:{h.port})
                      </option>
                    )}
                  </For>
                </select>
              </div>
            </Show>
          </div>

          {/* Note & Fingerprint */}
          <div>
            <label class={labelCls}>{props.labels.note}</label>
            <textarea
              rows={2}
              class={inputCls}
              value={note()}
              placeholder={props.labels.notePlaceholder}
              onInput={(e) => setNote(e.currentTarget.value)}
            />
          </div>

          <Show when={existing()?.hostFingerprint}>
            <div class="rounded border border-border-weak-base bg-v2-background-bg-deep px-3 py-2 text-[11px]">
              <div class="text-v2-text-text-muted">{props.labels.hostFingerprint}</div>
              <div class="mt-0.5 truncate font-mono text-v2-text-text-base">{existing()?.hostFingerprint}</div>
              <label class="mt-1.5 flex items-center gap-1.5 text-v2-text-text-muted cursor-pointer">
                <input
                  type="checkbox"
                  checked={resetHostKey()}
                  onChange={(e) => setResetHostKey(e.currentTarget.checked)}
                />
                {props.labels.resetHostKey}
              </label>
            </div>
          </Show>

          <Show when={testResult()}>
            {(res) => (
              <div
                class="flex items-start gap-2 rounded border px-3 py-2 text-xs"
                style={
                  res().ok
                    ? {
                        "border-color": "var(--ssh-success-border)",
                        "background-color": "var(--ssh-success-soft)",
                        color: "var(--ssh-success)",
                      }
                    : {
                        "border-color": "var(--ssh-danger-border)",
                        "background-color": "var(--ssh-danger-soft)",
                        color: "var(--ssh-danger)",
                      }
                }
              >
                <Show when={res().ok} fallback={<IconXCircle class="mt-0.5 size-4 shrink-0" />}>
                  <IconCheckCircle2 class="mt-0.5 size-4 shrink-0" />
                </Show>
                <div class="min-w-0 flex-1 break-all">
                  <Show when={res().ok} fallback={<span>{res().error || "Connection failed"}</span>}>
                    <div class="font-medium">{props.labels.testSuccess(Math.round(res().latencyMs))}</div>
                    <Show when={res().serverVersion}>
                      <div class="text-[11px] opacity-85">{res().serverVersion}</div>
                    </Show>
                    <Show when={res().fingerprint}>
                      <div class="font-mono text-[10px] opacity-75">{res().fingerprint}</div>
                    </Show>
                  </Show>
                </div>
              </div>
            )}
          </Show>
        </div>

        <div class="flex flex-wrap items-center justify-between gap-2 border-t border-border-weak-base px-4 py-3">
          <button
            type="button"
            class="inline-flex items-center gap-1.5 rounded border border-border-weak-base px-3 py-1.5 text-xs text-v2-text-text-base hover:bg-surface-base-hover disabled:opacity-50"
            disabled={testing() || saving()}
            onClick={() => void handleTest()}
          >
            <Show when={testing()}>
              <IconLoader2 class="size-3.5 animate-spin" />
            </Show>
            {testing() ? props.labels.testing : props.labels.testConnection}
          </button>

          <div class="flex items-center gap-2">
            <button
              type="button"
              class="rounded border border-border-weak-base px-3 py-1.5 text-xs text-v2-text-text-base hover:bg-surface-base-hover"
              disabled={saving()}
              onClick={() => props.onClose()}
            >
              {props.labels.cancel}
            </button>
            <Show when={!existing() && !isDuplicate()}>
              <button
                type="button"
                class="rounded border border-border-weak-base px-3 py-1.5 text-xs text-v2-text-text-strong hover:bg-surface-base-hover disabled:opacity-50"
                disabled={saving()}
                onClick={() => void doSave(false)}
              >
                {props.labels.save}
              </button>
            </Show>
            <button
              type="submit"
              class="inline-flex items-center gap-1.5 rounded px-3.5 py-1.5 text-xs font-medium hover:opacity-90 disabled:opacity-50"
              style={{
                "background-color": "var(--ssh-accent)",
                color: "var(--ssh-on-accent)",
              }}
              disabled={saving()}
            >
              <Show
                when={saving()}
                fallback={
                  <Show when={!existing() && !isDuplicate()}>
                    <IconTerminal class="size-3.5" />
                  </Show>
                }
              >
                <IconLoader2 class="size-3.5 animate-spin" />
              </Show>
              {saving()
                ? props.labels.saving
                : !existing() && !isDuplicate()
                  ? props.labels.saveAndConnect
                  : props.labels.save}
            </button>
          </div>
        </div>
      </form>
      </div>
    </Portal>
  )
}
