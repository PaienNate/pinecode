import { createMemo, type Accessor } from "solid-js"
import type { SessionInfo } from "@opencode/client/promise"
import { useGlobal, useServerCtx, type ServerCtx } from "@/runtime/server/runtime"
import { sessionPermissionRequest, sessionFormRequest } from "@/session/requests/session-request-tree"
import { needsUser } from "@/session/requests/auto-approve-machine"
import { ServerConnection } from "@/runtime/server/registry"
import { projectSettingsKey, useSettings } from "@/settings/model"
import { useTabs } from "@/shell/tabs/tabs"

type ServerData = ServerCtx["data"]

// Without a server (no session in view) the session reads as idle and read.
export function useSessionTabAvatarState(
  server: Accessor<ServerConnection.Key | undefined>,
  sessionId: Accessor<string>,
  root?: Accessor<boolean>,
  snapshot?: Accessor<SessionInfo | undefined>,
) {
  const global = useGlobal()
  const settings = useSettings()
  const connection = createMemo(() => global.servers.list().find((item) => ServerConnection.key(item) === server()))
  const serverCtx = useServerCtx(connection)

  const needsAttention = createMemo(() => {
    const ctx = serverCtx()

    if (!ctx) return false

    const project = projectSettingsKey(ctx.sdk.scope, ctx.data.session.get(sessionId())?.projectID)

    return attention(ctx, sessionId(), !!root?.(), settings.permissions.autoApproves(project))
  })

  const unread = createMemo(
    () => needsAttention() || (serverCtx()?.notification.session.unread(sessionId(), snapshot?.()) ?? false),
  )

  const loading = createMemo(() => {
    const data = serverCtx()?.data

    if (!data) return false

    if (needsAttention()) return false

    return running(data, sessionId(), !!root?.())
  })

  return { unread, loading, attention: needsAttention }
}

// The pending permission and form request that waits on the user anywhere in the session (or its family, for roots).
// A permission counts by the same rule as the dock, so one auto-approve gave up on still marks the session.
export function sessionRequests(ctx: ServerCtx, sessionId: string, root: boolean, autoApprove: boolean) {
  const data = ctx.data

  const sessions = root
    ? [...new Set([sessionId, ...data.session.family(sessionId)])].flatMap((id) => {
        const info = data.session.get(id)

        return info ? [info] : []
      })
    : data.session.list()

  return {
    permission: sessionPermissionRequest(sessions, (filter) => data.session.permission.list(filter), sessionId, (item) =>
      needsUser(ctx.autoApprove.state(item.id), autoApprove && item.metadata?.required !== true),
    ),
    form: sessionFormRequest(sessions, (sessionID: string) => data.session.form.list(sessionID), sessionId),
  }
}

export type SessionSidebarStatus = "input" | "failed" | "unread" | "running" | "idle"

// The same status the session tab avatar shows, readable for many sessions at once (to filter and sort the sidebar).
export function sessionStatus(
  ctx: ServerCtx,
  sessionId: string,
  input: { root: boolean; autoApprove: boolean; snapshot?: SessionInfo },
): SessionSidebarStatus {
  if (attention(ctx, sessionId, input.root, input.autoApprove)) return "input"

  if (running(ctx.data, sessionId, input.root)) return "running"

  if (ctx.notification.session.unread(sessionId, input.snapshot)) return "unread"

  if ((ctx.data.session.get(sessionId) ?? input.snapshot)?.outcome === "failed") return "failed"

  return "idle"
}

function attention(ctx: ServerCtx, sessionId: string, root: boolean, autoApprove: boolean) {
  const requests = sessionRequests(ctx, sessionId, root, autoApprove)

  return !!requests.permission || !!requests.form
}

// A root runs while any session in its family is busy.
function running(data: ServerData, sessionId: string, root: boolean) {
  if (root)
    return data.session
      .list()
      .some((session) => data.session.root(session.id) === sessionId && sessionBusy(data, session.id))

  return sessionBusy(data, sessionId)
}

export type SessionRequests = ReturnType<typeof sessionRequests>

export type WindowTabActivity = {
  readonly waiting: number
  /** Tabs that wait on the user or finished a run this window hasn't viewed: the taskbar badge's count. */
  readonly needsYou: number
  readonly failed: boolean
  readonly busy: boolean
}

/** Summarizes the open session tabs in the current window for OS taskbar status indicators. */
export function useWindowTabActivity(): Accessor<WindowTabActivity> {
  const tabs = useTabs()
  const global = useGlobal()
  const settings = useSettings()

  return createMemo(() =>
    tabs.visible
      .filter((tab) => tab.type === "session")
      .reduce<WindowTabActivity>(
        (summary, tab) => {
          const ctx = global.serverCtx(tab.server)

          if (!ctx) return summary
          const session = ctx.data.session.get(tab.sessionId)
          const muted = global.sessionPreferences.muted(tab.server, tab.sessionId)
          const autoApprove = settings.permissions.autoApproves(projectSettingsKey(ctx.sdk.scope, session?.projectID))
          const isWaiting = !muted && attention(ctx, tab.sessionId, true, autoApprove)
          const isBusy = running(ctx.data, tab.sessionId, true)
          const isUnread = !muted && !isWaiting && !isBusy && ctx.notification.session.unread(tab.sessionId)
          const isFailed = isUnread && session?.outcome === "failed"

          return {
            waiting: summary.waiting + (isWaiting ? 1 : 0),
            needsYou: summary.needsYou + (isWaiting || isUnread ? 1 : 0),
            failed: summary.failed || isFailed,
            busy: summary.busy || isBusy,
          }
        },
        { waiting: 0, needsYou: 0, failed: false, busy: false },
      ),
  )
}

// Like the TUI, work waiting in the inbox counts as busy; parked synthetic context does not.
export function sessionBusy(data: ServerData, sessionId: string) {
  return (
    data.session.status(sessionId) === "running" ||
    data.session.pending.list(sessionId).some((item) => item.type !== "synthetic")
  )
}

export type SidebarActivityState = "error" | "waiting" | "running" | "done" | "idle"

export type SidebarActivity = {
  /** Highest-priority summary state for the collapsed sidebar corner badge. */
  readonly state: SidebarActivityState
  readonly running: number
  readonly failed: number
  readonly waiting: number
  readonly done: number
}

export function summarizeSidebarActivity(counts: {
  running: number
  failed: number
  waiting: number
  done: number
}): SidebarActivity {
  const state: SidebarActivityState =
    counts.failed > 0
      ? "error"
      : counts.waiting > 0
        ? "waiting"
        : counts.running > 0
          ? "running"
          : counts.done > 0
            ? "done"
            : "idle"

  return {
    state,
    running: counts.running,
    failed: counts.failed,
    waiting: counts.waiting,
    done: counts.done,
  }
}

/**
 * Aggregates live AI session activity across open tabs and known root sessions on connected servers
 * so the collapsed sidebar icon can show running / error / waiting / completed badges.
 */
export function useSidebarActivity(fallbackUnread?: Accessor<boolean>): Accessor<SidebarActivity> {
  const tabs = useTabs()
  const global = useGlobal()
  const settings = useSettings()

  return createMemo(() => {
    const seen = new Set<string>()
    let runningCount = 0
    let failedCount = 0
    let waitingCount = 0
    let doneCount = 0

    const inspect = (server: ServerConnection.Key, ctx: ServerCtx, sessionId: string, snapshot?: SessionInfo) => {
      const rootId = ctx.data.session.root(sessionId)
      const dedupeKey = `${server}:${rootId}`

      if (seen.has(dedupeKey)) return
      seen.add(dedupeKey)

      const session = ctx.data.session.get(rootId) ?? snapshot

      if (session?.time.archived) return

      const muted = global.sessionPreferences.muted(server, rootId)
      const autoApprove = settings.permissions.autoApproves(projectSettingsKey(ctx.sdk.scope, session?.projectID))
      const isWaiting = !muted && attention(ctx, rootId, true, autoApprove)
      const isRunning = !isWaiting && running(ctx.data, rootId, true)
      const isUnread = !muted && !isWaiting && !isRunning && ctx.notification.session.unread(rootId, session)
      const isFailed = isUnread && session?.outcome === "failed"
      const isDone = isUnread && !isFailed

      if (isWaiting) waitingCount += 1

      if (isRunning) runningCount += 1

      if (isFailed) failedCount += 1

      if (isDone) doneCount += 1
    }

    for (const tab of tabs.visible) {
      if (tab.type !== "session") continue
      const ctx = global.serverCtx(tab.server)

      if (!ctx) continue
      inspect(tab.server, ctx, tab.sessionId)
    }

    for (const conn of global.servers.list()) {
      const server = ServerConnection.key(conn)
      const ctx = global.serverCtx(server)

      if (!ctx) continue

      for (const session of ctx.data.session.list()) {
        if (session.parentID || session.time.archived) continue
        inspect(server, ctx, session.id, session)
      }
    }

    if (
      failedCount === 0 &&
      waitingCount === 0 &&
      runningCount === 0 &&
      doneCount === 0 &&
      fallbackUnread?.()
    ) {
      doneCount = 1
    }

    return summarizeSidebarActivity({
      running: runningCount,
      failed: failedCount,
      waiting: waitingCount,
      done: doneCount,
    })
  })
}
