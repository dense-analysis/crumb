import { lstatSync } from "node:fs"
import { isAbsolute, resolve } from "node:path"
import type { Plugin } from "@opencode/plugin/tui"
import { command } from "./command.ts"

export default {
  id: "crumb.cli",
  setup({ keymap, renderer, ui, client, data, location }: Plugin.Context) {
    const directory = location?.directory ?? process.cwd()
    let pending: string | undefined
    let call: string | undefined

    // Give the real viewer the terminal until the reviewer quits.
    async function view(path: string) {
      try {
        if (!lstatSync(path).isFile()) throw new Error("Choose a regular review file")
        await renderer.suspend()
        try {
          const status = await Bun.spawn(command("crumb-viewer", "--", path), {
            stdin: "inherit", stdout: "inherit", stderr: "inherit",
          }).exited
          if (status !== 0) throw new Error("Could not open the review")
        } finally {
          renderer.resume()
        }
      } catch (error) {
        ui.toast.show({ variant: "error", message: String(error) })
      }
    }

    keymap.layer(() => ({
      mode: "global",
      commands: [{
        id: "crumb.review",
        title: "Review changes or open a CRUMB diff",
        slash: { name: "crumb-review", arguments: true },
        async run(input = "") {
          pending = call = undefined
          const args = input.trim() || "working"
          const web = /(^|\s)--web(\s|$)/.test(args)
          if (!web && args.endsWith(".crumb.diff")) return view(resolve(directory, args))

          const route = ui.router.current()
          const model = ui.model.current()
          const sessionID = route.type === "session" ? route.sessionID :
            (await client.session.create({
              title: "CRUMB", location,
              model: model && { providerID: model.providerID, id: model.modelID, variant: model.variant },
            })).id
          if (route.type !== "session") ui.router.navigate({ type: "session", sessionID })
          if (!web) pending = sessionID
          // OpenCode splits unquoted text into separate MCP prompt arguments.
          try {
            await client.session.command({
              sessionID, name: "crumb:review",
              text: JSON.stringify(web ? args : args + " --terminal-host"),
            })
          } catch (error) {
            pending = undefined
            ui.toast.show({ variant: "error", message: String(error) })
          }
        },
      }],
    }))

    // Only a local command can arm the viewer. Use the path returned by CRUMB.
    return data.listen(({ details: event }) => {
      if (!pending) return
      const { type, data } = event
      if (type === "session.tool.input.started" && data.sessionID === pending &&
          (data.name === "crumb_generate" || data.name === "crumb_answer")) {
        call = data.id
      }
      if (type === "session.tool.success" && data.sessionID === pending && data.id === call) {
        const first = data.content[0]
        const output = first?.type === "text" && /^Saved (.+\.crumb\.diff)(?:\n|$)/.exec(first.text)?.[1]
        if (output && isAbsolute(output)) {
          pending = undefined
          const route = ui.router.current()
          if (route.type === "session" && route.sessionID === data.sessionID) void view(output)
        }
      }
      if ((type === "session.execution.failed" || type === "session.execution.interrupted" ||
           type === "session.execution.succeeded") && data.sessionID === pending) pending = undefined
    })
  },
}
