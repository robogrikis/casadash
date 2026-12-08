# Contributing to CasaDash

CasaDash is free and open source, and meant to stay that way. You are welcome, and encouraged, to **use it, fork it, change it, and share your changes**.

## Fork it

You don't need permission to fork. Make it yours: new widgets, a different look, integrations for your own homelab. If you build something others could use, please open a pull request or link your fork in an issue so people can find it.

The license (GNU AGPL-3.0) asks one thing in return: **keep it free**. If you share a modified CasaDash, as files or as a service other people use over a network, share its source under the same license, keep the copyright and license notices, and keep the credits in [CREDITS.md](CREDITS.md).

## Report bugs and ideas

Open an issue. Useful details: how you run it (Docker, LXC script, binary), the version (`casadash --version`), what you did, what you expected, and what happened. **Remove private hostnames, IPs and tokens** from logs and screenshots first.

Security problems: please open a [private security advisory](https://github.com/robogrikis/casadash/security/advisories/new) instead of a public issue.

## Send a pull request

1. Fork the repo and create a branch.
2. Build and test (see [Develop](README.md#develop)):
   ```bash
   cd web && npm ci && npm run check && npm run build && cd ..
   go vet ./... && go test ./...
   ```
3. Keep changes focused and explain the *why* in the PR description.
4. Add tests for new behaviour, especially anything security-related (auth, tokens, uploads, the Docker agent).
5. If you add code, assets or ideas from another project, check its license is compatible with AGPL-3.0 and credit it in [CREDITS.md](CREDITS.md).

By contributing you agree that your contribution is licensed under the AGPL-3.0-or-later, like the rest of the project.

## AI-assisted contributions

Welcome. CasaDash itself is mostly AI-coded. Please say in the PR that AI helped, and review what it produced before you submit it: you are responsible for the change, not the tool. Agents should read [AGENTS.md](AGENTS.md).
