import { spawnSync } from "node:child_process"
import { expect, test } from "vitest"

// Windows does not deliver POSIX user signals.
test.skipIf(process.platform === "win32")(
  "an installed signal survives absent and removed subscribers",
  async () => {
    const child = spawnSync(
      process.execPath,
      [
        "--import", "tsx",
        "--input-type=module",
        "-e",
        `
    import { ProcessSignal } from ${JSON.stringify(new URL("./process-signal.ts", import.meta.url).href)};
    const deadline = setTimeout(() => process.exit(2), 10000);
    let ignored = 0;
    ProcessSignal.install("SIGUSR2", () => {
      console.log("ignored");
      if (++ignored === 2) {
        clearTimeout(deadline);
        process.exit(0);
      }
      const remove = ProcessSignal.subscribe("SIGUSR2", () => {
        console.log("captured");
        remove();
        process.kill(process.pid, "SIGUSR2");
      });
      process.kill(process.pid, "SIGUSR2");
    });
    process.kill(process.pid, "SIGUSR2");
  `,
      ],
      { encoding: "utf8", timeout: 12_000 },
    )
    expect(child.stderr).toBe("")
    expect(child.status).toBe(0)
    expect(child.stdout.trim().split("\n")).toEqual(["ignored", "captured", "ignored"])
  },
  15000,
)
