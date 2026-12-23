# CRUMB for code review

Ask your coding agent to turn staged changes, a working tree diff or a
branch comparison into an expandable Git review. Your agent writes short
previews using its current model. Open the review in a local browser to
expand any preview and see the exact lines that changed.

Install Git and restart your agent. On first startup the plugin
[downloads CRUMB and its viewer][setup] for your system and checks the
release checksum. You can reopen a saved `.crumb.diff` file offline or
share it with a reviewer. The file includes the full patch.

[setup]: https://github.com/dense-analysis/crumb/blob/main/docs/plugins.md
