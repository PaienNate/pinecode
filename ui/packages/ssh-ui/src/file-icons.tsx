import { type Component } from "solid-js"
import IconCode from "~icons/lucide/code"
import IconFile from "~icons/lucide/file"
import IconFileArchive from "~icons/lucide/file-archive"
import IconFileCode2 from "~icons/lucide/file-code-2"
import IconFileCog from "~icons/lucide/file-cog"
import IconFileImage from "~icons/lucide/file-image"
import IconFileJson from "~icons/lucide/file-json"
import IconFileKey from "~icons/lucide/file-key"
import IconFileMusic from "~icons/lucide/file-music"
import IconFileSpreadsheet from "~icons/lucide/file-spreadsheet"
import IconFileTerminal from "~icons/lucide/file-terminal"
import IconFileText from "~icons/lucide/file-text"
import IconFileVideo from "~icons/lucide/file-video"
import IconFolder from "~icons/lucide/folder"
import IconLink from "~icons/lucide/link"

type IconComp = Component<{ class?: string; style?: Record<string, string> }>

type FileVisual = {
  icon: IconComp
  color: string
  extensions: readonly string[]
}

const FILE_VISUALS: readonly FileVisual[] = [
  {
    icon: IconFileCode2,
    color: "var(--ssh-file-code)",
    extensions: [
      "js", "jsx", "mjs", "cjs", "ts", "tsx", "mts", "cts",
      "go", "rs", "py", "java", "kt", "swift", "c", "h", "cc",
      "cpp", "cxx", "hpp", "cs", "php", "rb", "scala", "lua", "r", "pl",
    ],
  },
  {
    icon: IconCode,
    color: "var(--ssh-file-markup)",
    extensions: ["html", "htm", "xml", "vue", "svelte", "css", "scss", "less", "graphql", "gql"],
  },
  {
    icon: IconFileTerminal,
    color: "var(--ssh-file-script)",
    extensions: ["sh", "bash", "zsh", "fish", "ps1", "bat", "cmd"],
  },
  {
    icon: IconFileJson,
    color: "var(--ssh-file-json)",
    extensions: ["json", "jsonc", "json5"],
  },
  {
    icon: IconFileCog,
    color: "var(--ssh-file-config)",
    extensions: ["yaml", "yml", "toml", "ini", "conf", "cfg", "env", "service", "socket", "timer", "nginx", "tf", "hcl", "proto"],
  },
  {
    icon: IconFileText,
    color: "var(--ssh-file-text)",
    extensions: ["txt", "md", "mdx", "rtf", "log", "properties", "diff", "patch"],
  },
  {
    icon: IconFileImage,
    color: "var(--ssh-file-image)",
    extensions: ["png", "jpg", "jpeg", "gif", "svg", "webp", "ico", "bmp", "avif"],
  },
  {
    icon: IconFileVideo,
    color: "var(--ssh-file-video)",
    extensions: ["mp4", "mkv", "avi", "mov", "webm", "flv"],
  },
  {
    icon: IconFileMusic,
    color: "var(--ssh-file-audio)",
    extensions: ["mp3", "wav", "flac", "ogg", "m4a", "aac"],
  },
  {
    icon: IconFileSpreadsheet,
    color: "var(--ssh-file-sheet)",
    extensions: ["csv", "tsv", "xls", "xlsx", "ods", "sql", "db", "sqlite", "sqlite3"],
  },
  {
    icon: IconFileArchive,
    color: "var(--ssh-file-archive)",
    extensions: ["zip", "rar", "tar", "gz", "tgz", "bz2", "xz", "7z", "iso", "deb", "rpm", "apk"],
  },
  {
    icon: IconFileKey,
    color: "var(--ssh-file-key)",
    extensions: ["pem", "key", "crt", "cer", "pub", "ppk", "p12", "pfx"],
  },
]

const SPECIAL_NAMES: Record<string, { icon: IconComp; color: string }> = {
  dockerfile: { icon: IconFileCog, color: "var(--ssh-file-code)" },
  makefile: { icon: IconFileTerminal, color: "var(--ssh-file-script)" },
  ".bashrc": { icon: IconFileTerminal, color: "var(--ssh-file-script)" },
  ".zshrc": { icon: IconFileTerminal, color: "var(--ssh-file-script)" },
  ".profile": { icon: IconFileTerminal, color: "var(--ssh-file-script)" },
  ".env": { icon: IconFileCog, color: "var(--ssh-file-config)" },
  ".gitignore": { icon: IconFileCog, color: "var(--ssh-file-text)" },
}

export function getFileVisual(name: string, isDir: boolean, isSymlink: boolean): { icon: IconComp; color: string } {
  if (isDir) return { icon: IconFolder, color: "var(--ssh-file-folder)" }
  if (isSymlink) return { icon: IconLink, color: "var(--ssh-file-symlink)" }
  const lower = name.toLowerCase()
  if (SPECIAL_NAMES[lower]) return SPECIAL_NAMES[lower]
  if (lower.startsWith(".env.")) return { icon: IconFileCog, color: "var(--ssh-file-config)" }
  if (lower.startsWith("dockerfile.")) return { icon: IconFileCog, color: "var(--ssh-file-code)" }
  const dot = lower.lastIndexOf(".")
  if (dot > 0 && dot < lower.length - 1) {
    const ext = lower.slice(dot + 1)
    const match = FILE_VISUALS.find((v) => v.extensions.includes(ext))
    if (match) return { icon: match.icon, color: match.color }
  }
  return { icon: IconFile, color: "var(--ssh-file-text)" }
}
