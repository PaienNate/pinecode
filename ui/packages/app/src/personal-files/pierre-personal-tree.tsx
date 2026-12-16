import "@pierre/trees/web-components"
import { FileTree, type FileTreeDirectoryHandle, type FileTreeItemHandle } from "@pierre/trees"
import { getIcon } from "@opencode/ui/icons/catalog"
import { createEffect, onCleanup, onMount } from "solid-js"

const FILE_TREE_ROW_HEIGHT = 28

/**
 * Matches `ui/packages/gui-plugins/src/file/pierre-tree.tsx` visual tokens and layout
 * so Personal Files looks and feels identical to the project File Explorer.
 */
const PERSONAL_TREE_CSS = `
  :host {
    color-scheme: inherit;
    --trees-font-family: var(--font-family-sans);
    --trees-font-size: 12px;
    --trees-fg: var(--v2-text-text-muted);
    --trees-fg-muted: var(--v2-text-text-muted);
    --trees-bg: var(--v2-background-bg-base);
    --trees-bg-muted: var(--v2-overlay-simple-overlay-hover);
    --trees-border-color: color-mix(in srgb, var(--v2-border-border-muted) 50%, transparent);
    --trees-indent-guide-bg: color-mix(in srgb, var(--v2-border-border-muted) 50%, transparent);
    --trees-selected-bg: var(--v2-overlay-simple-overlay-pressed);
    --trees-selected-fg: var(--v2-text-text-base);
    --trees-selected-focused-border-color: transparent;
    --trees-focus-ring-color: transparent;
    --trees-focus-ring-width: 0px;
    --trees-padding-inline: 8px;
    --trees-item-margin-x: 0px;
  }
  [data-file-tree-virtualized-root="true"] { padding-block-start: 4px; }
  [data-file-tree-virtualized-scroll="true"] { padding-block: 0 8px; padding-inline: 8px; overflow-x: auto; -webkit-overflow-scrolling: touch; }
  [data-file-tree-virtualized-list="true"] { width: max-content; min-width: max(100%, var(--file-tree-min-width, 0px)); }
  [data-item-section="spacing"] {
    padding-left: 0;
    padding-inline-start: calc(var(--trees-icon-width) / 2 - 0.5px);
  }
  [data-item-section="spacing-item"] {
    border-left: none;
    margin-right: 0;
    border-inline-start: 1px solid var(--trees-indent-guide-bg);
    margin-inline-end: calc(var(--trees-level-gap) - 1px);
    transform: none;
  }
  [data-item-section="spacing-item"] + [data-item-section="spacing-item"] {
    margin-left: 0;
    margin-inline-start: calc(var(--trees-item-row-gap) + var(--trees-icon-width) / 2 - 0.5px);
  }
  [data-type="item"][aria-expanded="false"] [data-item-section="icon"] > svg:first-child {
    transform: translateY(var(--trees-icon-nudge));
  }
  [data-type="item"][aria-expanded="true"] [data-item-section="icon"] > svg:first-child {
    transform: translateY(var(--trees-icon-nudge)) rotate(90deg);
  }
  button[data-type="item"] {
    --row-overlay: transparent;
    box-shadow: none !important;
    cursor: pointer;
    font-weight: 500;
  }
  button[data-type="item"]:hover,
  button[data-type="item"][data-item-context-hover="true"] {
    --row-overlay: var(--v2-overlay-simple-overlay-hover);
    background-color: var(--row-overlay) !important;
  }
  button[data-type="item"][data-item-selected="true"],
  button[data-type="item"][data-item-selected="true"]:hover {
    --row-overlay: var(--v2-overlay-simple-overlay-pressed);
    color: var(--v2-text-text-base) !important;
    background-color: var(--row-overlay) !important;
  }
  button[data-type="item"]::before,
  [data-item-section="decoration"]:empty { display: none !important; }
  [data-type="item"]:not([data-item-selected="true"]) > [data-item-section="icon"] > * {
    color: var(--v2-icon-icon-muted) !important;
  }
  [data-item-section="content"] { flex: 1 0 auto; max-width: none; overflow: visible; white-space: nowrap; }
`

function isDirectoryHandle(handle: FileTreeItemHandle | null | undefined): handle is FileTreeDirectoryHandle {
  return Boolean(handle?.isDirectory())
}

export function findPersonalTreeItemButton(event: Event): HTMLElement | undefined {
  for (const target of event.composedPath()) {
    if (target instanceof HTMLElement && target.dataset.type === "item" && target.dataset.itemPath) {
      return target
    }
  }
  return undefined
}

function stripTrailingSlash(path: string): string {
  return path.replace(/\/+$/, "")
}

export type PierrePersonalTreeProps = {
  /** Relative paths under the active root; directories end with "/". */
  paths: readonly string[]
  /** Relative directory paths (without trailing slash) currently expanded. */
  expandedPaths: readonly string[]
  /** Currently selected relative path (file or directory without trailing slash). */
  selectedPath?: string
  /** Optional key that forces a clean remount when switching root directories. */
  rootKey: string
  onExpansionChange: (relDir: string, expanded: boolean) => void
  onFileSelect: (relPath: string) => void
  onDirectorySelect: (relDir: string) => void
  onDirectoryDoubleClick: (relDir: string) => void
}

export function PierrePersonalTree(props: PierrePersonalTreeProps) {
  let wrapper: HTMLDivElement | undefined
  let tree: FileTree | undefined
  let widthHost: HTMLElement | undefined
  let widen: ResizeObserver | undefined
  let lastRootKey = ""
  let lastPathsKey = ""
  let maxMeasuredWidth = 0
  let syncing = false

  const teardown = () => {
    widen?.disconnect()
    widen = undefined
    const host = tree?.getFileTreeContainer()
    tree?.cleanUp()
    tree = undefined
    widthHost = undefined
    host?.remove()
    maxMeasuredWidth = 0
  }

  const mountTree = (paths: readonly string[], expanded: readonly string[], selected?: string) => {
    teardown()
    if (!wrapper) return

    const chevron = getIcon("chevron-right")
    const created = new FileTree({
      paths: [...paths],
      flattenEmptyDirectories: false,
      initialExpansion: "closed",
      initialExpandedPaths: [...expanded],
      initialSelectedPaths: selected ? [selected] : undefined,
      sort: "default",
      icons: {
        set: "complete",
        spriteSheet: `<svg data-icon-sprite aria-hidden="true" width="0" height="0" xmlns="http://www.w3.org/2000/svg"><symbol id="chevron-right" viewBox="${chevron.viewBox}" fill="none">${chevron.body}</symbol></svg>`,
        remap: {
          "file-tree-icon-chevron": { name: "chevron-right", width: 16, height: 16, viewBox: "0 0 16 16" },
        },
      },
      itemHeight: FILE_TREE_ROW_HEIGHT,
      middleTruncate: false,
      stickyFolders: false,
      dragAndDrop: false,
      unsafeCSS: PERSONAL_TREE_CSS,
      onExpansionChange: (change: { path: string; expanded: boolean }) => {
        if (syncing) return
        props.onExpansionChange(stripTrailingSlash(change.path), change.expanded)
      },
    } as unknown as ConstructorParameters<typeof FileTree>[0])

    tree = created
    created.render({ containerWrapper: wrapper })
    widthHost = created.getFileTreeContainer()
    widthHost?.classList.add("opencode-pierre-file-tree")

    const list = widthHost?.shadowRoot?.querySelector<HTMLElement>("[data-file-tree-virtualized-list]")
    const scroller = list?.closest<HTMLElement>("[data-file-tree-virtualized-scroll]")
    if (list && scroller) {
      widen = new ResizeObserver(() => {
        if (scroller.scrollWidth <= scroller.clientWidth) return
        const width = Math.ceil(list.getBoundingClientRect().width)
        if (width > maxMeasuredWidth) {
          maxMeasuredWidth = width
          widthHost?.style.setProperty("--file-tree-min-width", `${width}px`)
        }
      })
      widen.observe(list)
    }
  }

  onMount(() => {
    lastRootKey = props.rootKey
    lastPathsKey = props.paths.join("\0")
    mountTree(props.paths, props.expandedPaths, props.selectedPath)
  })

  // Sync tree data when root or paths change
  createEffect(() => {
    const rk = props.rootKey
    const paths = props.paths
    const expanded = props.expandedPaths
    const selected = props.selectedPath
    if (!wrapper) return

    const pathsKey = paths.join("\0")
    if (!tree || rk !== lastRootKey) {
      lastRootKey = rk
      lastPathsKey = pathsKey
      mountTree(paths, expanded, selected)
      return
    }

    if (pathsKey !== lastPathsKey) {
      lastPathsKey = pathsKey
      syncing = true
      try {
        tree.resetPaths([...paths], { initialExpandedPaths: [...expanded] })
        if (selected) {
          tree.getItem(selected)?.select()
        }
      } finally {
        syncing = false
      }
    }
  })

  // Sync expansion changes coming from outside (e.g. mkdir / upload auto-expanding target dir)
  createEffect(() => {
    const expanded = props.expandedPaths
    if (!tree) return
    syncing = true
    try {
      for (const dir of expanded) {
        const handle = tree.getItem(dir) ?? tree.getItem(`${dir}/`)
        if (isDirectoryHandle(handle) && !handle.isExpanded()) handle.expand()
      }
    } finally {
      syncing = false
    }
  })

  // Sync selected path highlight
  createEffect(() => {
    const selected = props.selectedPath
    if (!tree) return
    const current = tree.getSelectedPaths()
    if (selected ? current.length === 1 && current[0] === selected : current.length === 0) return
    syncing = true
    try {
      for (const existing of current) {
        if (existing !== selected) tree.getItem(existing)?.deselect()
      }
      if (selected) tree.getItem(selected)?.select()
    } finally {
      syncing = false
    }
  })

  onCleanup(teardown)

  return (
    <div
      ref={wrapper}
      data-component="file-tree-v2"
      data-total-rows={props.paths.length}
      class="group/file-tree-v2 h-full w-full min-h-0"
      onClick={(event) => {
        const item = findPersonalTreeItemButton(event)
        if (!item?.dataset.itemPath) return
        const clean = stripTrailingSlash(item.dataset.itemPath)
        if (item.dataset.itemType === "file") {
          props.onFileSelect(clean)
        } else {
          props.onDirectorySelect(clean)
        }
      }}
      onDblClick={(event) => {
        const item = findPersonalTreeItemButton(event)
        if (!item?.dataset.itemPath) return
        if (item.dataset.itemType !== "file") {
          props.onDirectoryDoubleClick(stripTrailingSlash(item.dataset.itemPath))
        }
      }}
    />
  )
}
