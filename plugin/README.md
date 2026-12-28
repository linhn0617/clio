# clio plugin for Claude Code

Registers clio with Claude Code: the MCP server (`clio mcp`) and the two hooks
(`clio recall` at session start, `clio file-history --hook` before Read and Bash).

The plugin does not contain the `clio` binary. Install it first and make sure
`clio` is on your `PATH` (see the [main README](../README.md#getting-started)).

```
claude plugin marketplace add linhn0617/clio
claude plugin install clio@linhn0617
```

Then build the index once with `clio index` and restart Claude Code.

## Use the plugin or `clio setup`, not both

`clio setup` writes the same MCP server and hooks into your Claude Code
settings. With both in place each hook runs twice and the MCP server is listed
twice (`clio` and `plugin:clio:clio`). If you already ran `clio setup`, run
`clio setup --uninstall` before installing the plugin (the index is kept).

`clio doctor` and `clio setup` only look at your settings files, so they do not
see hooks that come from the plugin.
