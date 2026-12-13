---
title: Writing a Linux guide
description: Check a documented guest scenario and preview the site before sharing it.
---

- Start with the observation that would reveal a bug. Explain what persists between restores. SHOULD
- Give the working directory, required guest programs and expected result. Label excerpts and local measurements. SHOULD
- Give each page a description and avoid em dashes in prose. Keep code within 112 columns with four-column tabs. MUST
- Use a single hyphen for Fuzztape flags. MUST

## Preview the site

This site targets md2html. Its navigation uses README pages directly.

From the repository root, use Bash, Node 22 or later, mdvet and md2html
with navigation and llms support. The build runs `style-gates.sh` and
checks links with mdvet. Set `CHROME` to the browser executable outside
the standard Brave installation on macOS.

```sh
site=$(mktemp -d)
sh scripts/build-site.sh "$site"
DOCS_BASE="file://$site" node scripts/check-render.mjs
```

Open `index.html` in the output directory. Remove that temporary directory
when finished. Run the [quickstart](quickstart.md) in a fresh module
before changing the installation instructions.
