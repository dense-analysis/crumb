import { fileURLToPath } from "node:url"
import manifest from "./package.json" with { type: "json" }

// Use Git's shell so the same launcher works with Git for Windows.
export function command(program: "crumb" | "crumb-viewer", ...args: string[]) {
  const launch = fileURLToPath(new URL("./launch.sh", import.meta.url))
  return ["git", "-c", "alias.crumb-plugin=!sh", "crumb-plugin", launch, manifest.version, program, ...args]
}
