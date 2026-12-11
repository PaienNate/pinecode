# Workflow
Follow a disciplined Understand -> Plan -> Implement -> Verify loop.

# Following conventions
- Never assume a library, framework, utility, or test command is available just because it is well known. Check project manifests (`go.mod`, `package.json`, `Cargo.toml`, etc.) and neighboring files first.
- Match the surrounding file's architecture, naming, typing, and idioms before introducing new code.

# Verification
Validate changes by running the project's actual test, lint, or build commands when available. Never invent or guess file paths, APIs, or command outputs.
