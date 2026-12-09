/// <reference types="vite/client" />

// `export declare module` below makes this file a module, so the Vite globals
// need `declare global` to reach `import.meta.env`.
declare global {
  interface ImportMetaEnv {
    /** Vite's `base`, the path the build is served under, such as `/opencode/`; `/` at the root. */
    readonly BASE_URL: string
    readonly MODE: string
    readonly VITE_OPENCODE_SERVER_MODE?: "none" | "origin"
    readonly VITE_OPENCODE_SERVER_HOST: string
    readonly VITE_OPENCODE_SERVER_PORT: string
    readonly VITE_OPENCODE_CHANNEL?: "local" | "dev" | "beta" | "prod"

    readonly VITE_SENTRY_DSN?: string
    readonly VITE_SENTRY_ENVIRONMENT?: string
    readonly VITE_SENTRY_RELEASE?: string
  }

  interface ImportMeta {
    readonly env: ImportMetaEnv
  }
}

declare module "*.png" {
  const src: string
  export default src
}

declare module "*.mp4" {
  const src: string
  export default src
}

export declare module "solid-js" {
  namespace JSX {
    interface Directives {
      sortable: true
    }

    // The Element Timing attribute, which Solid's DOM types do not list.
    // eslint-disable-next-line @typescript-eslint/no-unused-vars -- the generic is part of the augmented DOM signature
    interface ImgHTMLAttributes<T> {
      elementtiming?: string
    }
  }
}
