# clio plugin for Claude Code

Registers clio with Claude Code: the MCP server (`clio mcp`) and the two hooks
(`clio recall` at session start, `clio file-history --hook` before Read and Bash).

The plugin does not contain the `clio` binary. Install it first and make sure
`clio` is on your `PATH` (see the [main README](../README.md#getting-started)).
It needs a clio newer than v0.25.0: v0.25.0 and earlier do not recognise the
tool names a plugin's MCP server gets, so they index clio's own search results.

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

`clio doctor` only looks at your settings files, so with the plugin it reports
the hooks as "not installed" and the MCP server as "not registered". Ignore
those two lines: running the `clio install-hook` or `clio install-mcp` it
suggests would install everything a second time.

## Uninstall

```
claude plugin uninstall clio@linhn0617
claude plugin marketplace remove linhn0617
```

The index stays where it is.
