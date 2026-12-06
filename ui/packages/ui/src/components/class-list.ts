/** The `classList` map every wrapper in this package composes. */
export type ClassList = Record<string, boolean | undefined>

/**
 * Combines the `classList` a caller passed with a `class` string, the way
 * every wrapper in this package composes them.
 *
 * Both inputs are `unknown` on purpose: Kobalte types `classList` and `class`
 * as `any`, and this helper is the one place that narrows them, so call sites
 * stay free of `no-unsafe-*` reports.
 */
export const mergedClassList = (classList: unknown, className: unknown): ClassList => {
  const name = typeof className === "string" ? className : ""

  return {
    ...(classList && typeof classList === "object" ? (classList as ClassList) : {}),
    [name]: name !== "",
  }
}
