// Only the registration surface of OpenCode's server plugin API is needed.
interface MCPRegistry {
  transform(register: (editor: {
    set(name: string, server: {
      type: "local"
      command: string[]
      codemode: boolean
    }): void
  }) => void): Promise<unknown>
}

export default {
  id: "crumb",
  async setup({ mcp }: { mcp: MCPRegistry }) {
    await mcp.transform(editor => {
      editor.set("crumb", {
        type: "local",
        command: ["crumb", "-mcp"],
        codemode: false,
      })
    })
  },
}
