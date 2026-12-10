# Karibako

Karibako gives each coding task its own local VM and lets you bring selected commits and artifacts back to the host. Install or upgrade with the commands in the [README](../README.md#install-or-upgrade), then follow the setup guide for your host:

- [Windows 11 x64](setup.md)
- [Native Linux x86-64](linux.md)
- [Native macOS](macos.md)
- [Alpine inside WSL2](wsl2.md)

## First sandbox

```sh
karibako create fix-parser --repo . --ref HEAD
karibako exec fix-parser -- go test ./...
karibako export fix-parser --commits --artifacts
karibako review fix-parser
karibako destroy fix-parser
```

Commit changes inside `/workspace` and write outputs to `/artifacts` to export them. Run `karibako check offline --repo .` to confirm that a project's inputs are available before you start a sandbox. To hand an export to a teammate, run `karibako review-packet create NAME GENERATION review.zip`; they can check it with `karibako review-packet verify review.zip`.

The [README quickstart](../README.md#quickstart-your-first-sandbox) walks through the workflow, and the [CLI reference](cli.md) lists every command and flag. Use [Linux guest images](linux-guests.md) or [Windows guest VMs](windows-guests.md) to choose a guest, and [Extending a sandbox](extensions.md) for packs and host services. The [configuration reference](configuration.md) lists every manifest and host configuration key.
