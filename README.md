# kwinl

[![tests](https://img.shields.io/github/actions/workflow/status/zigai/kwinl/ci.yml?branch=master&label=tests&labelColor=30363d)](https://github.com/zigai/kwinl/actions/workflows/ci.yml)
[![release](https://img.shields.io/github/v/release/zigai/kwinl?label=release&color=blue&logo=github&labelColor=30363d)](https://github.com/zigai/kwinl/releases/latest)
[![go](https://img.shields.io/github/go-mod/go-version/zigai/kwinl?label=&logo=go&logoColor=white&labelColor=30363d)](go.mod)
[![license](https://img.shields.io/github/license/zigai/kwinl?label=license&labelColor=30363d)](LICENSE)

Declarative window placement and control for KDE Plasma (KWin) via D-Bus. Launch apps into exact pixel, percentage, or tiled geometries, batch-start multi-window layouts from YAML or JSON templates, capture your current desktop into a reusable template, and control existing windows, virtual desktops, and pointer input from the CLI.

![kwinl launching and placing Kate, Konsole, and KCalc into declared KWin geometries](assets/demo.avif)

## Installation

```sh
go install github.com/zigai/kwinl@latest
```

Prebuilt release archives and Linux `.deb`/`.rpm` packages are available on the [releases page](https://github.com/zigai/kwinl/releases/latest), or build from source with `go build -o kwinl .`.

Requires KDE Plasma with KWin and session D-Bus access. Optional pointer input (`kwinl mouse click` and `kwinl mouse scroll`) uses `ydotoold` on Wayland or `xdotool` on X11.

## Quick start

```sh
# Launch one app into a specific geometry (pixels or monitor percentages)
kwinl place --app org.kde.konsole --geom 0,0,50%,100% --cmd "konsole"

# Batch-launch a full workspace from a YAML or JSON layout
kwinl launch layout.yaml
kwinl layouts launch work

# Snapshot currently open windows into a reusable layout template
kwinl capture layout.yaml

# Query and control existing windows, virtual desktops, or pointer state
kwinl windows list --desktop current
kwinl windows move --app code --pos 100,100
kwinl desktops set 2
kwinl mouse location
```

## Layouts

```yaml
version: 1.0.0
timeout: 8s
presets:
  - name: editor
    app: org.kde.kate
    command: [kate, src/rate-limit.ts]
    geometry:
      x: 24
      "y": 24
      width: 764
      height: 852
    monitor: DP-1
    desktop: Desktop 1
  - name: terminal
    app: com.mitchellh.ghostty
    command: [ghostty]
    tile: right
```

Saved layouts are stored in `~/.config/kwinl`.

Each preset matches by `app` (application ID), `match` (title regex), or both (OR logic). `command` accepts a string array or a scalar string and expands `$VAR` and `${VAR}` environment variables.

### Preset fields

| Field        | Required         | Description                                                                                               |
| ------------ | ---------------- | --------------------------------------------------------------------------------------------------------- |
| `name`       | yes              | Preset identifier                                                                                         |
| `app`        | one of app/match | Application ID to match (e.g., `org.kde.konsole`)                                                         |
| `match`      | one of app/match | Regex pattern to match window title (e.g., `^Firefox$`)                                                   |
| `command`    | yes              | Command to launch (array recommended, string accepted)                                                    |
| `geometry`   | yes\*            | Window geometry with `x`, `y`, `width`, `height` (pixels or percentages)                                  |
| `tile`       | no               | Quick-tile mode: `left`, `right`, `top`, `bottom`, `top-left`, `top-right`, `bottom-left`, `bottom-right` |
| `anchor`     | no               | Anchor point for positioning (default `top-left`)                                                         |
| `monitor`    | no               | Target monitor (index or name like `DP-1`)                                                                |
| `desktop`    | no               | Target virtual desktop (1-based index or name)                                                            |
| `maximized`  | no               | Maximize state: `horizontal`, `vertical`, or `both`                                                       |
| `fullscreen` | no               | Set to `true` to make window fullscreen                                                                   |
| `centered`   | no               | Set to `true` to center window (overrides `x`, `y`, `anchor`)                                             |
| `pinned`     | no               | Set to `true` to show window on all virtual desktops                                                      |
| `minimized`  | no               | Set to `true` to start window minimized                                                                   |
| `keepAbove`  | no               | Set to `true` to keep window above others                                                                 |
| `keepBelow`  | no               | Set to `true` to keep window below others                                                                 |

\* `geometry` is required unless `tile` is set. `tile` cannot be combined with `centered`, `maximized`, or `fullscreen`.

## Commands

```text
$ kwinl --help
kwinl loads temporary KWin scripts via D-Bus that intercept newly created
windows and move/resize them to the requested geometry.

Usage:
  kwinl [command]

Available Commands:
  capture     Capture currently open windows into a layout template
  cleanup     Unload orphaned kwinl scripts
  completion  Generate the autocompletion script for the specified shell
  desktops    Inspect and change KWin virtual desktops
  help        Help about any command
  launch      Batch launch windows from a YAML/JSON template
  layouts     Manage saved layouts in ~/.config/kwinl
  mouse       Inspect and synthesize pointer input
  place       Launch a command and place its window at a specific geometry
  validate    Validate a layout template without launching
  windows     Search and control existing KWin windows

Flags:
  -h, --help      help for kwinl
  -v, --verbose   verbose output
      --version   version for kwinl

Use "kwinl [command] --help" for more information about a command.
```

## License

[AGPL-3.0](LICENSE)
