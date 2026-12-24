package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"math"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"reflect"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/dop251/goja"
	"github.com/godbus/dbus/v5"
	prettytable "github.com/jedib0t/go-pretty/v6/table"
	"github.com/jedib0t/go-pretty/v6/text"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
	"github.com/zigai/naja"
	"golang.org/x/term"
	"gopkg.in/yaml.v3"
)

const (
	dbusDestination    = "org.kde.KWin"
	dbusScriptingPath  = "/Scripting"
	dbusScriptingIface = "org.kde.kwin.Scripting"
	dbusScriptIface    = "org.kde.kwin.Script"
	scriptObjectPrefix = "/Scripting/Script"
	defaultTimeoutSec  = 8
	layoutVersion      = "1.0.0"

	exitCodeInternal     = 1
	exitCodeUsage        = 2
	exitCodeDBusFailure  = 10
	exitCodeLoadFailed   = 11
	exitCodeLaunchFailed = 20
	exitCodeNoMatch      = 30
	exitCodeInterrupted  = 130
	exitCodeTerminated   = 143

	captureObjectPath = "/io/github/kwinl/Capture"
	captureIface      = "io.github.kwinl.Capture"

	placeObjectPath = "/io/github/kwinl/Place"
	placeIface      = "io.github.kwinl.Place"

	fieldLayout = "layout"
	formatJSON  = "json"

	geometryReasonMustBePositive = "must be > 0"

	mouseBackendAuto    = "auto"
	mouseBackendYdotool = "ydotool"
	mouseBackendXdotool = "xdotool"

	windowActionActivate       = "activate"
	windowActionRaise          = "raise"
	windowActionLower          = "lower"
	windowActionMinimize       = "minimize"
	windowActionUnminimize     = "unminimize"
	windowActionKeepAbove      = "keep-above"
	windowActionKeepBelow      = "keep-below"
	windowActionUnsetAbove     = "unset-keep-above"
	windowActionUnsetBelow     = "unset-keep-below"
	windowActionClearStacking  = "clear-stacking"
	windowActionClose          = "close"
	windowActionToggleAbove    = "toggle-keep-above"
	windowActionToggleBelow    = "toggle-keep-below"
	windowActionToggleMinimize = "toggle-minimize"
)

const (
	windowGeometryModeMove   windowGeometryMode = "move"
	windowGeometryModeResize windowGeometryMode = "resize"
	windowGeometryModeSet    windowGeometryMode = "set-geometry"
)

var (
	errInvalidCommandExpectedStringOrStringArray = errors.New(
		"invalid command: expected string or string array",
	)
	errInvalidCommandExpectedStringArray = errors.New(
		"invalid command: expected string array",
	)
	errAlreadyOwned             = errors.New("already owned")
	errNoCapturePayloadReceived = errors.New(
		"no payload received from KWin script",
	)
	errNoPlacementCallbackReceived = errors.New("no placement callback received")
	errNoMatchingWindow            = errors.New("no matching window found")
	errNoCurrentDesktop            = errors.New("no current desktop reported by KWin")
	errNoMouseInputBackend         = errors.New(
		"no mouse input backend found; install ydotool or xdotool",
	)
	errYdotoolSocketLocation = errors.New(
		"cannot locate ydotool daemon socket: XDG_RUNTIME_DIR and YDOTOOL_SOCKET are unset",
	)
	errXdotoolOnWayland = errors.New(
		"xdotool is not supported in a Wayland session; start ydotoold and use --backend ydotool",
	)
	errXdotoolWithoutDisplay         = errors.New("xdotool requires an X11 DISPLAY")
	errInvalidScriptName             = errors.New("invalid kwinl script name")
	errSplitCommandUnfinishedEscape  = errors.New("unfinished escape at end of command")
	errSplitCommandUnterminatedQuote = errors.New("unterminated quote in command")
	errInterruptedBySIGINT           = errors.New("interrupted by SIGINT")
	errInterruptedBySIGTERM          = errors.New("interrupted by SIGTERM")
	errInterruptedBySignal           = errors.New("interrupted by signal")
)

var validAnchors = []string{
	"top-left", "top-center", "top-right",
	"center-left", "center", "center-right",
	"bottom-left", "bottom-center", "bottom-right",
}

var validWindowActions = []string{
	windowActionActivate,
	windowActionRaise,
	windowActionLower,
	windowActionMinimize,
	windowActionUnminimize,
	windowActionKeepAbove,
	windowActionKeepBelow,
	windowActionUnsetAbove,
	windowActionUnsetBelow,
	windowActionClearStacking,
	windowActionClose,
	windowActionToggleAbove,
	windowActionToggleBelow,
	windowActionToggleMinimize,
}

var (
	version = "dev"
	commit  = "none"
	dirty   = ""

	verboseFlag bool

	placeAppFlag       string
	placeMatchFlag     string
	placeGeomFlag      string
	placeAnchorFlag    string
	placeMonitorFlag   string
	placeDesktopFlag   string
	placeTimeoutFlag   string
	placeCommandFlag   string
	placeKeepFlag      bool
	placeCenteredFlag  bool
	placePinnedFlag    bool
	placeMinimizedFlag bool
	placeKeepAboveFlag bool
	placeKeepBelowFlag bool
	launchTimeoutFlag  string

	windowIDFlag      string
	windowAppFlag     string
	windowMatchFlag   string
	windowClassFlag   string
	windowDesktopFlag string
	windowMonitorFlag string
	windowTimeoutFlag string
	windowStateFlags  []string
	windowLimitFlag   int
	windowAllFlag     bool
	windowJSONFlag    bool
	windowFullFlag    bool
	windowAnyFlag     bool
	windowPosFlag     string
	windowSizeFlag    string
	windowGeomFlag    string

	desktopJSONFlag    bool
	desktopFullFlag    bool
	desktopTimeoutFlag string

	mouseJSONFlag         bool
	mouseFullFlag         bool
	mouseAllFlag          bool
	mouseTimeoutFlag      string
	mouseButtonFlag       string
	mouseRepeatFlag       int
	mouseAtFlag           string
	mouseBackendFlag      string
	mouseScrollAmountFlag int

	layoutsJSONFlag         bool
	layoutsFullFlag         bool
	captureTimeoutFlag      string
	captureInferCommandFlag bool
	captureIncludeUnknown   bool
	captureCurrentDesktop   bool
	captureMonitorFilter    string
)

var rootCmd = &cobra.Command{
	Use:           "kwinl",
	Short:         "KWin window placement tool",
	SilenceUsage:  true,
	SilenceErrors: true,
	Long: `kwinl loads temporary KWin scripts via D-Bus that intercept newly created
windows and move/resize them to the requested geometry.`,
	Version: versionText(),
}

var placeCmd = &cobra.Command{
	Use:   "place [--app <app-id>] [--match <regex>] --geom <x>,<y>,<w>,<h> --cmd \"<command>\" [flags]",
	Short: "Launch a command and place its window at a specific geometry",
	Long: `Loads a temporary KWin script via D-Bus that intercepts newly created
windows matching the specified application ID or title pattern and moves/resizes
them to the requested geometry. Only windows created after the script loads are affected.

Geometry values can be absolute pixels (e.g., 100) or percentages (e.g., 50%).
Percentages are relative to the target monitor's dimensions.

At least one of --app or --match is required. When both are provided, either can
trigger a match (OR logic).`,
	Example: `  kwinl place --app org.kde.konsole --geom 50,50,900,700 --timeout 8s --cmd "konsole --separate"
  kwinl place --app org.kde.konsole --geom 0,0,50%,100% --anchor top-left --cmd "konsole"
  kwinl place --match "^Firefox.*Private" --geom 0,0,50%,100% --cmd "firefox --private-window"
  kwinl place --app firefox --match "YouTube" --geom 0,0,50%,100% --cmd firefox`,
	DisableFlagsInUseLine: true,
	SilenceUsage:          true,
	SilenceErrors:         true,
	Args:                  cobra.NoArgs,
	RunE:                  runPlace,
}

var launchCmd = &cobra.Command{
	Use:   "launch [config.yaml|config.yml|config.json|-] [--timeout <duration>]",
	Short: "Batch launch windows from a YAML/JSON template",
	Long: `Reads a template file containing multiple window presets and launches
all specified applications with their configured geometries.

Use "-" to read a template from stdin, or pipe directly with no positional args.`,
	Example: `  kwinl launch layout.yaml
  kwinl launch -
  cat layout.yaml | kwinl launch
  kwinl launch workspace.json --timeout 15s`,
	Args:          cobra.MaximumNArgs(1),
	SilenceUsage:  true,
	SilenceErrors: true,
	RunE:          runLaunch,
}

var windowsCmd = &cobra.Command{
	Use:   "windows",
	Short: "Search and control existing KWin windows",
}

var windowsSearchCmd = &cobra.Command{
	Use:     "list [flags]",
	Aliases: []string{"search", "ls"},
	Short:   "List existing windows",
	Long: `Search existing KWin windows by internal ID, application ID, or title regex.
With no selectors, all manageable windows are listed.`,
	Example: `  kwinl windows list
  kwinl windows list --app code
  kwinl windows list --app code --match "^/work/project - Visual Studio Code$"
  kwinl windows list --json --match "Firefox"`,
	Args:          cobra.NoArgs,
	SilenceUsage:  true,
	SilenceErrors: true,
	RunE:          runWindowsSearch,
}

var (
	windowsMoveCmd   = newWindowsGeometryCmd(windowGeometryModeMove, "Move existing windows")
	windowsResizeCmd = newWindowsGeometryCmd(
		windowGeometryModeResize,
		"Resize existing windows",
	)
	windowsSetGeometryCmd = newWindowsGeometryCmd(
		windowGeometryModeSet,
		"Set existing window geometry",
	)
)

var desktopsCmd = &cobra.Command{
	Use:   "desktops",
	Short: "Inspect and change KWin virtual desktops",
}

var desktopsListCmd = &cobra.Command{
	Use:           "list",
	Short:         "List virtual desktops",
	Args:          cobra.NoArgs,
	SilenceUsage:  true,
	SilenceErrors: true,
	RunE:          runDesktopsList,
}

var desktopsCurrentCmd = &cobra.Command{
	Use:           "current",
	Short:         "Print the current virtual desktop",
	Args:          cobra.NoArgs,
	SilenceUsage:  true,
	SilenceErrors: true,
	RunE:          runDesktopsCurrent,
}

var desktopsCountCmd = &cobra.Command{
	Use:           "count",
	Short:         "Print the virtual desktop count",
	Args:          cobra.NoArgs,
	SilenceUsage:  true,
	SilenceErrors: true,
	RunE:          runDesktopsCount,
}

var desktopsSetCmd = &cobra.Command{
	Use:           "set <name|id|index>",
	Short:         "Switch to a virtual desktop",
	Args:          cobra.ExactArgs(1),
	SilenceUsage:  true,
	SilenceErrors: true,
	RunE:          runDesktopsSet,
}

var mouseCmd = &cobra.Command{
	Use:   "mouse",
	Short: "Inspect and synthesize pointer input",
}

var mouseLocationCmd = &cobra.Command{
	Use:           "location",
	Short:         "Print the current pointer location",
	Args:          cobra.NoArgs,
	SilenceUsage:  true,
	SilenceErrors: true,
	RunE:          runMouseLocation,
}

var mouseHoveredWindowCmd = &cobra.Command{
	Use:           "hovered-window",
	Aliases:       []string{"window"},
	Short:         "Print windows below the pointer",
	Args:          cobra.NoArgs,
	SilenceUsage:  true,
	SilenceErrors: true,
	RunE:          runMouseHoveredWindow,
}

var mouseClickCmd = &cobra.Command{
	Use:           "click",
	Short:         "Click at the current or requested pointer location",
	Args:          cobra.NoArgs,
	SilenceUsage:  true,
	SilenceErrors: true,
	RunE: func(cmd *cobra.Command, args []string) error {
		return runMouseClick("")
	},
}

var mouseScrollCmd = &cobra.Command{
	Use:           "scroll --amount <signed-ticks>",
	Short:         "Scroll at the current or requested pointer location",
	Args:          cobra.NoArgs,
	SilenceUsage:  true,
	SilenceErrors: true,
	RunE:          runMouseScroll,
}

var layoutsCmd = &cobra.Command{
	Use:   "layouts",
	Short: "Manage saved layouts in ~/.config/kwinl",
}

var layoutsListCmd = &cobra.Command{
	Use:           "list",
	Short:         "List saved layouts from ~/.config/kwinl",
	Args:          cobra.NoArgs,
	SilenceUsage:  true,
	SilenceErrors: true,
	RunE:          runLayoutsList,
}

var layoutsRemoveCmd = &cobra.Command{
	Use:   "remove <name>",
	Short: "Remove a saved layout by name",
	Long: `Removes a layout from ~/.config/kwinl.

Name can be a basename (without extension) or an explicit filename.`,
	Args:          cobra.ExactArgs(1),
	SilenceUsage:  true,
	SilenceErrors: true,
	RunE:          runLayoutsRemove,
}

var layoutsLaunchCmd = &cobra.Command{
	Use:   "launch <name> [--timeout <duration>]",
	Short: "Launch a saved layout by name",
	Long: `Launches a layout from ~/.config/kwinl.

Name can be a basename (without extension) or an explicit filename.`,
	Args:          cobra.ExactArgs(1),
	SilenceUsage:  true,
	SilenceErrors: true,
	RunE:          runLayoutsLaunch,
}

var captureCmd = &cobra.Command{
	Use:   "capture [layout.yaml|layout.yml|layout.json|-] [flags]",
	Short: "Capture currently open windows into a layout template",
	Long: `Captures the geometry/monitor/desktop of currently open windows and writes a YAML
or JSON template (based on output file extension) suitable for use with "kwinl launch".

By default, only windows with a known application ID are included. App IDs are read from
desktopFileName and fall back to appId when needed. Use --include-unknown
to also capture windows without an application ID (these will be matched by window title).

Maximized and fullscreen states are captured and will be restored when launching.

If --infer-command is enabled (default), each preset uses:
  command: ["gtk-launch", "<app-id>"]
This is a best-effort launcher and may not reproduce multi-window apps exactly.

If a captured preset has no launch command, capture prints a warning and that preset
must be edited before using "kwinl launch".`,
	Example: `  kwinl capture
  kwinl capture -
  kwinl capture layout.yaml
  kwinl capture layout.json --include-unknown
  kwinl capture layout.yml --current-desktop
  kwinl capture layout.yaml --monitor DP-1`,
	Args:          cobra.MaximumNArgs(1),
	SilenceUsage:  true,
	SilenceErrors: true,
	RunE:          runCapture,
}

var validateCmd = &cobra.Command{
	Use:   "validate <layout-file>",
	Short: "Validate a layout template without launching",
	Long: `Validates a YAML/JSON layout file for syntax errors, missing fields, ` +
		`and invalid values without launching any windows.`,
	Args:          cobra.ExactArgs(1),
	SilenceUsage:  true,
	SilenceErrors: true,
	RunE:          runValidate,
}

var cleanupCmd = &cobra.Command{
	Use:           "cleanup",
	Short:         "Unload orphaned kwinl scripts",
	Long:          `Discovers and unloads KWin scripts matching kwinl-* pattern.`,
	Args:          cobra.NoArgs,
	SilenceUsage:  true,
	SilenceErrors: true,
	RunE:          runCleanup,
}

var cleanupDryRunFlag bool

var regexTokenRE = regexp.MustCompile(`\\(?s:.)|[\[\]]`)

var captureNumericScalarKeys = map[string]struct{}{
	"x":      {},
	"y":      {},
	"width":  {},
	"height": {},
}

var (
	validMaximizedValues = []string{"", "horizontal", "vertical", "both"}
	validTileValues      = []string{
		"",
		"left", "right", "top", "bottom",
		"top-left", "top-right", "bottom-left", "bottom-right",
	}
)

var envVarRE = regexp.MustCompile(`\$\{[a-zA-Z_][a-zA-Z0-9_]*\}|\$[a-zA-Z_][a-zA-Z0-9_]*`)

type GeomValue struct {
	Value   int
	Percent bool
}

type ParsedGeometry struct {
	X GeomValue
	Y GeomValue
	W GeomValue
	H GeomValue
}

type Config struct {
	App        string
	Match      string
	Geom       ParsedGeometry
	Anchor     string
	Monitor    string
	Desktop    string
	Pinned     bool
	Minimized  bool
	KeepAbove  bool
	KeepBelow  bool
	Timeout    time.Duration
	Cmd        []string
	ScriptName string
	ScriptPath string
	TempDir    string
	JSFile     string
}

type PresetGeometry struct {
	X      string `json:"x"      yaml:"x"`
	Y      string `json:"y"      yaml:"y"`
	Width  string `json:"width"  yaml:"width"`
	Height string `json:"height" yaml:"height"`
}

type presetGeometryValue string

type Preset struct {
	Name       string         `json:"name"                 yaml:"name"`
	App        string         `json:"app,omitempty"        yaml:"app,omitempty"`
	Match      string         `json:"match,omitempty"      yaml:"match,omitempty"`
	Command    CommandSpec    `json:"command"              yaml:"command"`
	Geometry   PresetGeometry `json:"geometry"             yaml:"geometry"`
	Tile       string         `json:"tile,omitempty"       yaml:"tile,omitempty"`
	Anchor     string         `json:"anchor,omitempty"     yaml:"anchor,omitempty"`
	Monitor    string         `json:"monitor,omitempty"    yaml:"monitor,omitempty"`
	Desktop    string         `json:"desktop,omitempty"    yaml:"desktop,omitempty"`
	Maximized  string         `json:"maximized,omitempty"  yaml:"maximized,omitempty"`
	FullScreen bool           `json:"fullscreen,omitempty" yaml:"fullscreen,omitempty"`
	Centered   bool           `json:"centered,omitempty"   yaml:"centered,omitempty"`
	Pinned     bool           `json:"pinned,omitempty"     yaml:"pinned,omitempty"`
	Minimized  bool           `json:"minimized,omitempty"  yaml:"minimized,omitempty"`
	KeepAbove  bool           `json:"keepAbove,omitempty"  yaml:"keepAbove,omitempty"`
	KeepBelow  bool           `json:"keepBelow,omitempty"  yaml:"keepBelow,omitempty"`
}

type Template struct {
	Version string   `json:"version,omitempty" yaml:"version,omitempty"`
	Timeout string   `json:"timeout,omitempty" yaml:"timeout,omitempty"`
	Presets []Preset `json:"presets"           yaml:"presets"`
}

type layoutFile struct {
	Base string
	File string
	Path string
}

type trackedScript struct {
	Name         string `json:"name"`
	ObjectPath   string `json:"objectPath,omitempty"`
	ServiceOwner string `json:"serviceOwner,omitempty"`
	MarkerPath   string `json:"-"`
}

type CommandSpec []string

type ValidationError struct {
	Field   string
	Value   string
	Message string
}

type GeometryError struct {
	Component string
	Value     string
	Reason    string
}

type TemplateError struct {
	Path   string
	Reason string
	Err    error
}

type PresetError struct {
	Preset string
	Field  string
	Err    error
}

type CommandError struct {
	Reason string
}

type ExitError struct {
	Code     int
	Err      error
	Reported bool
}

type ScriptPathError struct {
	Reason string
}

type captureOptions struct {
	InferCommand   bool
	IncludeUnknown bool
	CurrentDesktop bool
	MonitorFilter  string
}

type windowSelector struct {
	ID      string
	App     string
	Match   string
	Class   string
	Desktop string
	Monitor string
	States  []string
	Any     bool
	Limit   int
}

type windowSearchConfig struct {
	Selector   windowSelector
	Timeout    time.Duration
	JSONOutput bool
	FullOutput bool
	ScriptName string
	TempDir    string
	JSFile     string
}

type windowActionConfig struct {
	Selector   windowSelector
	Action     string
	All        bool
	Timeout    time.Duration
	ScriptName string
	TempDir    string
	JSFile     string
}

type windowGeometryMode string

type pointGeometry struct {
	X GeomValue
	Y GeomValue
}

type sizeGeometry struct {
	W GeomValue
	H GeomValue
}

type windowGeometryConfig struct {
	Selector   windowSelector
	Mode       windowGeometryMode
	All        bool
	Timeout    time.Duration
	Point      pointGeometry
	Size       sizeGeometry
	Geom       ParsedGeometry
	ScriptName string
	TempDir    string
	JSFile     string
}

type windowInfo struct {
	ID            string   `json:"id"`
	App           string   `json:"app"`
	AppIDs        []string `json:"appIds"`
	Caption       string   `json:"caption"`
	ResourceClass string   `json:"resourceClass,omitempty"`
	ResourceName  string   `json:"resourceName,omitempty"`
	Geometry      string   `json:"geometry"`
	Monitor       string   `json:"monitor"`
	Desktop       string   `json:"desktop"`
	DesktopIndex  int      `json:"desktopIndex,omitempty"`
	Minimized     bool     `json:"minimized"`
	KeepAbove     bool     `json:"keepAbove"`
	KeepBelow     bool     `json:"keepBelow"`
	FullScreen    bool     `json:"fullscreen"`
	OnAllDesktops bool     `json:"onAllDesktops"`
}

type windowSearchPayload struct {
	Windows []windowInfo `json:"windows"`
}

type desktopInfo struct {
	ID               string `json:"id"`
	Name             string `json:"name"`
	Index            int    `json:"index"`
	X11DesktopNumber int    `json:"x11DesktopNumber,omitempty"`
	Current          bool   `json:"current"`
}

type desktopPayload struct {
	Desktops []desktopInfo `json:"desktops,omitempty"`
	Current  *desktopInfo  `json:"current,omitempty"`
	Count    int           `json:"count,omitempty"`
}

type mouseLocationPayload struct {
	X       int    `json:"x"`
	Y       int    `json:"y"`
	Monitor string `json:"monitor"`
}

type mousePoint struct {
	X int
	Y int
}

type externalCommand struct {
	Name string
	Args []string
}

type humanWrapFunc func(string, int) []string

//exhaustruct:optional
type tableColumn struct {
	heading  string
	fixed    bool
	minWidth int
	wrap     humanWrapFunc
}

//exhaustruct:optional
type tableRenderOptions struct {
	columns      []tableColumn
	rows         [][]string
	emptyMessage string
	full         bool
	width        int
}

type sizedColumn struct {
	heading string
	width   int
	wrap    humanWrapFunc
}

type launchPresetRun struct {
	Label      string
	ScriptName string
	JSFile     string
	Command    []string
	JSConfig   jsPlacementConfig
}

type captureReceiver struct {
	ch chan string
}

type placeReceiver struct {
	ch chan placeResult
}

type placeResult struct {
	CallbackToken string
	Success       bool
	WindowID      string
	Caption       string
	Geometry      string
	Message       string
}

type capturePayload struct {
	Presets []struct {
		Name       string `json:"name"`
		App        string `json:"app"`
		Match      string `json:"match"`
		Monitor    string `json:"monitor"`
		Desktop    string `json:"desktop"`
		Anchor     string `json:"anchor"`
		Maximized  string `json:"maximized"`
		FullScreen bool   `json:"fullscreen"`
		Pinned     bool   `json:"pinned"`
		Geom       struct {
			X      string `json:"x"`
			Y      string `json:"y"`
			Width  string `json:"width"`
			Height string `json:"height"`
		} `json:"geometry"`
		Command []string `json:"command"`
	} `json:"presets"`
}

type splitCommandParser struct {
	args     []string
	buf      strings.Builder
	inSingle bool
	inDouble bool
	escaped  bool
	inArg    bool
}

type jsPlacementConfig struct {
	ScriptName      string
	App             string
	Match           string
	Anchor          string
	Monitor         string
	Desktop         string
	Tile            string
	Pinned          bool
	Minimized       bool
	KeepAbove       bool
	KeepBelow       bool
	Maximized       string
	FullScreen      bool
	Geom            ParsedGeometry
	Verbose         bool
	CallbackService string
	CallbackToken   string
	KeepMode        bool
}

type jsWindowSearchConfig struct {
	ScriptName string
	Selector   windowSelector
	Verbose    bool
	Service    string
}

type jsWindowActionConfig struct {
	ScriptName      string
	Selector        windowSelector
	Action          string
	All             bool
	Verbose         bool
	CallbackService string
	CallbackToken   string
}

type jsWindowGeometryConfig struct {
	ScriptName      string
	Selector        windowSelector
	Mode            windowGeometryMode
	All             bool
	Verbose         bool
	CallbackService string
	CallbackToken   string
	Point           pointGeometry
	Size            sizeGeometry
	Geom            ParsedGeometry
}

func (v *presetGeometryValue) UnmarshalJSON(data []byte) error {
	if len(data) == 0 || string(data) == "null" {
		*v = ""
		return nil
	}

	var asString string
	if err := json.Unmarshal(data, &asString); err == nil {
		*v = presetGeometryValue(asString)
		return nil
	}

	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()

	var asNumber json.Number
	if err := decoder.Decode(&asNumber); err != nil {
		return fmt.Errorf("decode preset geometry number: %w", err)
	}

	*v = presetGeometryValue(asNumber.String())

	return nil
}

func (pg *PresetGeometry) UnmarshalJSON(data []byte) error {
	if len(data) == 0 || string(data) == "null" {
		*pg = PresetGeometry{X: "", Y: "", Width: "", Height: ""}
		return nil
	}

	type rawPresetGeometry struct {
		X      presetGeometryValue `json:"x"`
		Y      presetGeometryValue `json:"y"`
		Width  presetGeometryValue `json:"width"`
		Height presetGeometryValue `json:"height"`
	}

	var raw rawPresetGeometry
	if err := json.Unmarshal(data, &raw); err != nil {
		return fmt.Errorf("unmarshal preset geometry: %w", err)
	}

	*pg = PresetGeometry{
		X:      string(raw.X),
		Y:      string(raw.Y),
		Width:  string(raw.Width),
		Height: string(raw.Height),
	}

	return nil
}

func (c *CommandSpec) UnmarshalJSON(data []byte) error {
	if len(data) == 0 || string(data) == "null" {
		*c = nil
		return nil
	}

	var asString string
	if err := json.Unmarshal(data, &asString); err == nil {
		parsed, err := splitCommand(asString)
		if err != nil {
			return fmt.Errorf("invalid command: %w", err)
		}

		*c = CommandSpec(parsed)

		return nil
	}

	var asSlice []string
	if err := json.Unmarshal(data, &asSlice); err != nil {
		return errInvalidCommandExpectedStringOrStringArray
	}

	*c = CommandSpec(asSlice)

	return nil
}

func (c *CommandSpec) UnmarshalYAML(value *yaml.Node) error {
	switch value.Kind {
	case yaml.ScalarNode:
		parsed, err := splitCommand(value.Value)
		if err != nil {
			return fmt.Errorf("invalid command: %w", err)
		}

		*c = CommandSpec(parsed)

		return nil
	case yaml.SequenceNode:
		var asSlice []string
		if err := value.Decode(&asSlice); err != nil {
			return errInvalidCommandExpectedStringArray
		}

		*c = CommandSpec(asSlice)

		return nil
	case yaml.DocumentNode:
		if len(value.Content) != 1 {
			return errInvalidCommandExpectedStringOrStringArray
		}

		return c.UnmarshalYAML(value.Content[0])
	case yaml.MappingNode, yaml.AliasNode:
		return errInvalidCommandExpectedStringOrStringArray
	case 0:
		*c = nil
		return nil
	default:
		return errInvalidCommandExpectedStringOrStringArray
	}
}

func (e *ValidationError) Error() string {
	if e.Value != "" {
		return fmt.Sprintf("invalid %s %q: %s", e.Field, e.Value, e.Message)
	}

	return fmt.Sprintf("invalid %s: %s", e.Field, e.Message)
}

func (e *GeometryError) Error() string {
	if e.Value != "" {
		return fmt.Sprintf("geometry %s: invalid value %q: %s", e.Component, e.Value, e.Reason)
	}

	return fmt.Sprintf("geometry %s: %s", e.Component, e.Reason)
}

func (e *TemplateError) Error() string {
	if e.Err != nil {
		return fmt.Sprintf("template %q: %s: %v", e.Path, e.Reason, e.Err)
	}

	return fmt.Sprintf("template %q: %s", e.Path, e.Reason)
}

func (e *TemplateError) Unwrap() error {
	return e.Err
}

func (e *PresetError) Error() string {
	if e.Field != "" {
		return fmt.Sprintf("preset %s: %s: %v", e.Preset, e.Field, e.Err)
	}

	if e.Err != nil {
		return fmt.Sprintf("preset %s: %v", e.Preset, e.Err)
	}

	return fmt.Sprintf("preset %s: unknown error", e.Preset)
}

func (e *PresetError) Unwrap() error {
	return e.Err
}

func (e *CommandError) Error() string {
	return e.Reason
}

func (e *ExitError) Error() string {
	if e.Err != nil {
		return e.Err.Error()
	}

	return fmt.Sprintf("exit code %d", e.Code)
}

func (e *ExitError) Unwrap() error {
	return e.Err
}

func newExitError(code int, err error) *ExitError {
	return &ExitError{Code: code, Err: err, Reported: false}
}

func reportedExitError(code int, err error) *ExitError {
	return &ExitError{Code: code, Err: err, Reported: true}
}

func (e *ScriptPathError) Error() string {
	return "unexpected loadScript return: " + e.Reason
}

func newWindowsActionCmd(action string, short string) *cobra.Command {
	cmd := &cobra.Command{
		Use:   action + " [flags]",
		Short: short,
		Long: `Find existing KWin windows by internal ID, application ID, or title regex,
then apply this action to the topmost match. Use --all to apply the action to
all matching windows.`,
		Example: fmt.Sprintf(`  kwinl windows %[1]s --id 123
  kwinl windows %[1]s --app code --match "^/work/project - Visual Studio Code$"
  kwinl windows %[1]s --match "Firefox" --all`, action),
		Args:          cobra.NoArgs,
		SilenceUsage:  true,
		SilenceErrors: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			return runWindowsAction(action)
		},
	}

	addWindowActionFlags(cmd)

	return cmd
}

func newWindowsGeometryCmd(mode windowGeometryMode, short string) *cobra.Command {
	cmd := &cobra.Command{
		Use:   string(mode) + " [flags]",
		Short: short,
		Long: `Find existing KWin windows by internal ID, application ID, title regex,
class regex, desktop, monitor, or state, then change the geometry of the topmost
match. Use --all to apply the change to every matching window.`,
		Example:       windowGeometryExample(mode),
		Args:          cobra.NoArgs,
		SilenceUsage:  true,
		SilenceErrors: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			return runWindowsGeometry(mode)
		},
	}

	addWindowGeometryFlags(cmd, mode)

	return cmd
}

func windowGeometryExample(mode windowGeometryMode) string {
	switch mode {
	case windowGeometryModeMove:
		return `  kwinl windows move --id 123 --pos 100,100
  kwinl windows move --app code --pos 10%,0 --all
  kwinl windows move --match "Firefox" --pos 0,0 --limit 2 --all`
	case windowGeometryModeResize:
		return `  kwinl windows resize --id 123 --size 800,600
  kwinl windows resize --app code --size 50%,100% --all
  kwinl windows resize --match "Firefox" --size 1200,800 --limit 2 --all`
	case windowGeometryModeSet:
		return `  kwinl windows set-geometry --id 123 --geom 100,100,800,600
  kwinl windows set-geometry --app code --geom 0,0,50%,100% --all
  kwinl windows set-geometry --match "Firefox" --geom 0,0,1200,800 --limit 2 --all`
	default:
		return ""
	}
}

func addWindowSelectorFlags(cmd *cobra.Command) {
	cmd.Flags().StringVar(&windowIDFlag, "id", "", "KWin internal window ID to match")
	cmd.Flags().StringVarP(&windowAppFlag, "app", "a", "", "application ID to match")
	cmd.Flags().
		StringVarP(&windowMatchFlag, "match", "m", "", "regex pattern to match window title")
	cmd.Flags().
		StringVar(&windowClassFlag, "class", "", "regex pattern to match window resource class or name")
	cmd.Flags().
		StringVar(&windowDesktopFlag, "desktop", "", "virtual desktop to match (1-based index, name, id, or current)")
	cmd.Flags().
		StringVar(&windowMonitorFlag, "monitor", "", "monitor to match (index like 0, 1 or name like DP-1)")
	cmd.Flags().
		StringArrayVar(&windowStateFlags, "state", nil, "window state to match; repeat for multiple states")
	cmd.Flags().
		BoolVar(&windowAnyFlag, "any", false, "match any provided selector instead of requiring all selectors")
	cmd.Flags().IntVar(
		&windowLimitFlag,
		"limit",
		0,
		"maximum number of matching windows to return or affect (0 means unlimited)",
	)
}

func addWindowSearchFlags(cmd *cobra.Command) {
	addWindowSelectorFlags(cmd)
	cmd.Flags().BoolVar(&windowJSONFlag, "json", false, "write search results as JSON")
	cmd.Flags().
		BoolVar(&windowFullFlag, "full", false, "show complete values using an adaptive layout")
	cmd.Flags().
		StringVarP(&windowTimeoutFlag, "timeout", "t", "2s", "timeout duration (e.g., 2s, 500ms)")
}

func addWindowActionFlags(cmd *cobra.Command) {
	addWindowSelectorFlags(cmd)
	cmd.Flags().BoolVar(&windowAllFlag, "all", false, "apply action to all matching windows")
	cmd.Flags().
		StringVarP(&windowTimeoutFlag, "timeout", "t", "2s", "timeout duration (e.g., 2s, 500ms)")
}

func addWindowGeometryFlags(cmd *cobra.Command, mode windowGeometryMode) {
	addWindowActionFlags(cmd)

	switch mode {
	case windowGeometryModeMove:
		cmd.Flags().StringVar(&windowPosFlag, "pos", "", "target position as x,y")
	case windowGeometryModeResize:
		cmd.Flags().StringVar(&windowSizeFlag, "size", "", "target size as width,height")
	case windowGeometryModeSet:
		cmd.Flags().
			StringVarP(&windowGeomFlag, "geom", "g", "", "target geometry as x,y,width,height")
	}
}

func addDesktopQueryFlags(cmd *cobra.Command) {
	cmd.Flags().BoolVar(&desktopJSONFlag, "json", false, "write result as JSON")
	cmd.Flags().
		BoolVar(&desktopFullFlag, "full", false, "show complete values using an adaptive layout")
	cmd.Flags().
		StringVarP(&desktopTimeoutFlag, "timeout", "t", "2s", "timeout duration (e.g., 2s, 500ms)")
}

func addMouseQueryFlags(cmd *cobra.Command) {
	cmd.Flags().BoolVar(&mouseJSONFlag, "json", false, "write result as JSON")
	cmd.Flags().
		BoolVar(&mouseFullFlag, "full", false, "show complete values using an adaptive layout")
	cmd.Flags().
		StringVarP(&mouseTimeoutFlag, "timeout", "t", "2s", "timeout duration (e.g., 2s, 500ms)")
}

func addMouseInputFlags(cmd *cobra.Command) {
	cmd.Flags().StringVar(&mouseAtFlag, "at", "", "move pointer to x,y before sending input")
	cmd.Flags().
		StringVar(&mouseBackendFlag, "backend", mouseBackendAuto, "input backend: auto, ydotool, or xdotool")
}

func addMouseClickFlags(cmd *cobra.Command, includeButton bool) {
	addMouseInputFlags(cmd)

	if includeButton {
		cmd.Flags().
			StringVar(&mouseButtonFlag, "button", "left", "button to click: left, right, or middle")
	}

	cmd.Flags().IntVar(&mouseRepeatFlag, "repeat", 1, "number of clicks to send")
}

//nolint:gochecknoinits // cobra setup uses init for flag wiring.
func init() {
	rootCmd.SetVersionTemplate("{{.Version}}\n")
	rootCmd.PersistentFlags().BoolVarP(&verboseFlag, "verbose", "v", false, "verbose output")

	placeCmd.Flags().StringVarP(&placeAppFlag, "app", "a", "", "application ID to match")
	placeCmd.Flags().
		StringVarP(&placeMatchFlag, "match", "m", "", "regex pattern to match window title")
	placeCmd.Flags().StringVarP(
		&placeGeomFlag,
		"geom",
		"g",
		"",
		"geometry as x,y,w,h (or w,h with --centered; values can be pixels or percentages like 50%)",
	)
	placeCmd.Flags().
		StringVar(&placeAnchorFlag, "anchor", "top-left", "anchor point for positioning")
	placeCmd.Flags().
		StringVar(&placeMonitorFlag, "monitor", "", "target monitor (index like 0, 1 or name like DP-1)")
	placeCmd.Flags().
		StringVar(&placeDesktopFlag, "desktop", "", "target virtual desktop (1-based index or name)")
	placeCmd.Flags().
		StringVarP(&placeTimeoutFlag, "timeout", "t", "8s", "timeout duration (e.g., 8s, 500ms)")
	placeCmd.Flags().StringVarP(&placeCommandFlag, "cmd", "c", "", "command to run (quoted string)")
	placeCmd.Flags().
		BoolVar(&placeKeepFlag, "keep", false, "keep script active and re-enforce geometry")
	placeCmd.Flags().
		BoolVar(&placeCenteredFlag, "centered", false, "center window on monitor (sets x=50%, y=50%, anchor=center)")
	placeCmd.Flags().
		BoolVar(&placePinnedFlag, "pinned", false, "show window on all virtual desktops")
	placeCmd.Flags().BoolVar(&placeMinimizedFlag, "minimized", false, "start window minimized")
	placeCmd.Flags().BoolVar(&placeKeepAboveFlag, "keep-above", false, "keep window above others")
	placeCmd.Flags().BoolVar(&placeKeepBelowFlag, "keep-below", false, "keep window below others")
	launchCmd.Flags().
		StringVarP(&launchTimeoutFlag, "timeout", "t", "", "timeout override (e.g., 10s)")
	layoutsLaunchCmd.Flags().
		StringVarP(&launchTimeoutFlag, "timeout", "t", "", "timeout override (e.g., 10s)")

	addWindowSearchFlags(windowsSearchCmd)

	addDesktopQueryFlags(desktopsListCmd)
	addDesktopQueryFlags(desktopsCurrentCmd)
	desktopsCountCmd.Flags().
		StringVarP(&desktopTimeoutFlag, "timeout", "t", "2s", "timeout duration (e.g., 2s, 500ms)")
	desktopsSetCmd.Flags().
		StringVarP(&desktopTimeoutFlag, "timeout", "t", "2s", "timeout duration (e.g., 2s, 500ms)")

	addMouseQueryFlags(mouseLocationCmd)
	addMouseQueryFlags(mouseHoveredWindowCmd)
	mouseHoveredWindowCmd.Flags().
		BoolVar(&mouseAllFlag, "all", false, "return all manageable windows below the pointer")
	addMouseClickFlags(mouseClickCmd, true)
	mouseScrollCmd.Flags().
		StringVar(&mouseAtFlag, "at", "", "move pointer to x,y before sending input")
	mouseScrollCmd.Flags().
		StringVar(&mouseBackendFlag, "backend", mouseBackendAuto, "input backend: auto, ydotool, or xdotool")
	mouseScrollCmd.Flags().
		IntVar(&mouseScrollAmountFlag, "amount", 0, "signed scroll ticks; positive scrolls down, negative scrolls up")

	captureCmd.Flags().
		StringVarP(&captureTimeoutFlag, "timeout", "t", "2s", "capture timeout (e.g., 2s, 500ms)")
	captureCmd.Flags().BoolVar(
		&captureInferCommandFlag,
		"infer-command",
		true,
		"infer a best-effort launcher command using gtk-launch",
	)
	captureCmd.Flags().BoolVarP(
		&captureIncludeUnknown,
		"include-unknown",
		"u",
		false,
		"include windows without desktopFileName/appId "+
			"(matched by title; may require manual command)",
	)
	captureCmd.Flags().
		BoolVarP(&captureCurrentDesktop, "current-desktop", "d", false, "only capture windows on current desktop")
	captureCmd.Flags().
		StringVarP(&captureMonitorFilter, "monitor", "M", "", "only capture windows on specified monitor")

	cleanupCmd.Flags().BoolVarP(&cleanupDryRunFlag, "dry-run", "n", false, "list without unloading")

	layoutsCmd.AddCommand(layoutsListCmd)
	layoutsCmd.AddCommand(layoutsRemoveCmd)
	layoutsCmd.AddCommand(layoutsLaunchCmd)
	layoutsListCmd.Flags().BoolVar(&layoutsJSONFlag, "json", false, "write layout list as JSON")
	layoutsListCmd.Flags().
		BoolVar(&layoutsFullFlag, "full", false, "show complete values using an adaptive layout")

	windowsCmd.AddCommand(windowsSearchCmd)
	windowsCmd.AddCommand(newWindowsActionCmd(windowActionActivate, "Activate an existing window"))
	windowsCmd.AddCommand(newWindowsActionCmd(windowActionRaise, "Raise an existing window"))
	windowsCmd.AddCommand(newWindowsActionCmd(windowActionLower, "Lower an existing window"))
	windowsCmd.AddCommand(newWindowsActionCmd(windowActionMinimize, "Minimize existing windows"))
	windowsCmd.AddCommand(
		newWindowsActionCmd(windowActionUnminimize, "Unminimize existing windows"),
	)
	windowsCmd.AddCommand(
		newWindowsActionCmd(
			windowActionToggleMinimize,
			"Toggle minimized state on existing windows",
		),
	)
	windowsCmd.AddCommand(
		newWindowsActionCmd(windowActionKeepAbove, "Keep existing windows above others"),
	)
	windowsCmd.AddCommand(
		newWindowsActionCmd(windowActionKeepBelow, "Keep existing windows below others"),
	)
	windowsCmd.AddCommand(
		newWindowsActionCmd(windowActionUnsetAbove, "Clear keep-above on existing windows"),
	)
	windowsCmd.AddCommand(
		newWindowsActionCmd(windowActionUnsetBelow, "Clear keep-below on existing windows"),
	)
	windowsCmd.AddCommand(
		newWindowsActionCmd(windowActionToggleAbove, "Toggle keep-above on existing windows"),
	)
	windowsCmd.AddCommand(
		newWindowsActionCmd(windowActionToggleBelow, "Toggle keep-below on existing windows"),
	)
	windowsCmd.AddCommand(
		newWindowsActionCmd(windowActionClearStacking, "Clear keep-above and keep-below"),
	)
	windowsCmd.AddCommand(newWindowsActionCmd(windowActionClose, "Close existing windows"))
	windowsCmd.AddCommand(windowsMoveCmd)
	windowsCmd.AddCommand(windowsResizeCmd)
	windowsCmd.AddCommand(windowsSetGeometryCmd)

	desktopsCmd.AddCommand(desktopsListCmd)
	desktopsCmd.AddCommand(desktopsCurrentCmd)
	desktopsCmd.AddCommand(desktopsCountCmd)
	desktopsCmd.AddCommand(desktopsSetCmd)

	mouseCmd.AddCommand(mouseLocationCmd)
	mouseCmd.AddCommand(mouseHoveredWindowCmd)
	mouseCmd.AddCommand(mouseClickCmd)
	mouseCmd.AddCommand(mouseScrollCmd)

	rootCmd.AddCommand(placeCmd)
	rootCmd.AddCommand(launchCmd)
	rootCmd.AddCommand(windowsCmd)
	rootCmd.AddCommand(desktopsCmd)
	rootCmd.AddCommand(mouseCmd)
	rootCmd.AddCommand(layoutsCmd)
	rootCmd.AddCommand(captureCmd)
	rootCmd.AddCommand(validateCmd)
	rootCmd.AddCommand(cleanupCmd)
	rootCmd.InitDefaultCompletionCmd()
	configureCompletionCommand(rootCmd)
	naja.OrderBuiltins(rootCmd, nil)
	capitalizeFlagDescriptions(rootCmd)
	naja.Apply(rootCmd)
}

func capitalizeFlagDescriptions(cmd *cobra.Command) {
	visit := func(f *pflag.Flag) {
		if f.Usage == "" || strings.HasPrefix(f.Usage, "-") || strings.HasPrefix(f.Usage, "kwinl") {
			return
		}

		r, size := utf8.DecodeRuneInString(f.Usage)
		if unicode.IsLower(r) {
			f.Usage = string(unicode.ToUpper(r)) + f.Usage[size:]
		}
	}
	cmd.Flags().VisitAll(visit)
	cmd.PersistentFlags().VisitAll(visit)

	for _, child := range cmd.Commands() {
		capitalizeFlagDescriptions(child)
	}
}

func configureCompletionCommand(root *cobra.Command) {
	completion, _, err := root.Find([]string{"completion"})
	if err != nil || completion == root {
		return
	}

	completion.Args = func(cmd *cobra.Command, args []string) error {
		if len(args) == 0 {
			return nil
		}

		return &ValidationError{
			Field:   "shell",
			Value:   args[0],
			Message: "valid shells: bash, fish, powershell, zsh",
		}
	}
	completion.RunE = func(cmd *cobra.Command, args []string) error {
		return cmd.Help()
	}
}

func verbosef(format string, args ...any) {
	if verboseFlag {
		fmt.Fprintf(os.Stderr, "[verbose] "+format+"\n", args...)
	}
}

func main() {
	log.SetFlags(0)
	log.SetPrefix("kwinl: ")

	if err := rootCmd.Execute(); err != nil {
		if shouldLogError(err) {
			log.Println(err)
		}

		os.Exit(exitCodeFor(err))
	}
}

func shouldLogError(err error) bool {
	var ee *ExitError
	return !errors.As(err, &ee) || !ee.Reported
}

func exitCodeFor(err error) int {
	if ee, ok := errors.AsType[*ExitError](err); ok {
		return ee.Code
	}

	if _, isNajaUsage := errors.AsType[*naja.UsageError](err); isNajaUsage ||
		errors.Is(err, naja.ErrSubcommandRequired) ||
		isUsageError(err) || isCobraUsageError(err) {
		return exitCodeUsage
	}

	return exitCodeInternal
}

func isCobraUsageError(err error) bool {
	if err == nil {
		return false
	}

	message := err.Error()

	usagePrefixes := []string{
		"unknown command ",
		"unknown flag: ",
		"unknown shorthand flag: ",
		"flag needs an argument: ",
		"invalid argument ",
	}
	for _, prefix := range usagePrefixes {
		if strings.HasPrefix(message, prefix) {
			return true
		}
	}

	return strings.Contains(message, " arg(s)")
}

func isUsageError(err error) bool {
	if _, ok := errors.AsType[*ValidationError](err); ok {
		return true
	}

	if _, ok := errors.AsType[*GeometryError](err); ok {
		return true
	}

	if _, ok := errors.AsType[*TemplateError](err); ok {
		return true
	}

	if _, ok := errors.AsType[*PresetError](err); ok {
		return true
	}

	var ce *CommandError

	return errors.As(err, &ce)
}

func isValidAnchor(anchor string) bool {
	return slices.Contains(validAnchors, anchor)
}

func removeTempDirWarn(tempDir string) {
	if err := os.RemoveAll(tempDir); err != nil {
		log.Printf("warning: failed to remove temp dir %s: %v", tempDir, err)
	}
}

func closeDBusConnWarn(conn *dbus.Conn) {
	if err := conn.Close(); err != nil {
		log.Printf("warning: failed to close D-Bus connection: %v", err)
	}
}

func initPlaceCallback(conn *dbus.Conn) (*placeReceiver, string, error) {
	recv := &placeReceiver{ch: make(chan placeResult, 1)}
	callbackService := fmt.Sprintf(
		"io.github.kwinl.Place.p%d.r%s",
		os.Getpid(),
		generateRandomSuffix(),
	)

	verbosef("registering D-Bus service %s", callbackService)

	reply, err := conn.RequestName(callbackService, dbus.NameFlagDoNotQueue)
	if err != nil {
		return nil, "", newExitError(
			exitCodeDBusFailure,
			fmt.Errorf("cannot acquire place D-Bus name %q: %w", callbackService, err),
		)
	}

	if reply != dbus.RequestNameReplyPrimaryOwner {
		return nil, "", newExitError(
			exitCodeDBusFailure,
			fmt.Errorf("cannot acquire place D-Bus name %q: %w", callbackService, errAlreadyOwned),
		)
	}

	if err := conn.Export(recv, dbus.ObjectPath(placeObjectPath), placeIface); err != nil {
		return nil, "", newExitError(
			exitCodeDBusFailure,
			fmt.Errorf("cannot export place D-Bus object: %w", err),
		)
	}

	return recv, callbackService, nil
}

func loadPlaceScriptPath(conn *dbus.Conn, cfg Config) (string, error) {
	scriptPath, err := loadScript(conn, cfg.JSFile, cfg.ScriptName)
	if err == nil {
		return scriptPath, nil
	}

	if warning, ok := errors.AsType[*ScriptPathError](err); ok {
		log.Printf("warning: %v", warning)
		return scriptPath, nil
	}

	return "", newExitError(exitCodeLoadFailed, fmt.Errorf("loadScript failed: %w", err))
}

func runPlace(cmd *cobra.Command, args []string) error {
	cfg, err := parseAndValidatePlace()
	if err != nil {
		return err
	}

	defer removeTempDirWarn(cfg.TempDir)

	verbosef("connecting to session D-Bus")

	conn, err := dbus.ConnectSessionBus()
	if err != nil {
		return newExitError(
			exitCodeDBusFailure,
			fmt.Errorf("cannot connect to session D-Bus: %w", err),
		)
	}

	defer closeDBusConnWarn(conn)

	recv, callbackService, err := initPlaceCallback(conn)
	if err != nil {
		return err
	}

	verbosef("writing script to %s", cfg.JSFile)

	if err := writeJSFile(cfg, callbackService, placeKeepFlag); err != nil {
		return fmt.Errorf("failed to write JS file: %w", err)
	}

	verbosef("loading script %s", cfg.ScriptName)

	scriptPath, err := loadPlaceScriptPath(conn, cfg)
	if err != nil {
		return err
	}

	verbosef("script loaded at path %s", scriptPath)

	defer unloadScript(conn, cfg.ScriptName)

	verbosef("running script")

	if err := runScript(conn, cfg.ScriptName, scriptPath); err != nil {
		return newExitError(exitCodeLoadFailed, err)
	}

	verbosef("launching command: %v", cfg.Cmd)

	cmdProc, err := launchCommand(cfg.Cmd)
	if err != nil {
		return newExitError(exitCodeLaunchFailed, fmt.Errorf("failed to launch command: %w", err))
	}

	return waitForPlaceCommand(cfg.Timeout, recv.ch, cmdProc, placeKeepFlag)
}

func waitForPlaceCommand(
	timeout time.Duration,
	results <-chan placeResult,
	cmdProc *exec.Cmd,
	keepMode bool,
) error {
	cmds := []*exec.Cmd{cmdProc}

	waitAndCleanup := func() error {
		if err := waitForPlacement(timeout, results, cmds); err != nil {
			if shouldCleanupStartedCommands(err) {
				cleanupStartedCommands(cmds)
			}

			return err
		}

		return nil
	}

	if keepMode {
		verbosef("keep mode: waiting for initial placement callback (timeout: %s)", timeout)

		if err := waitAndCleanup(); err != nil {
			return err
		}

		verbosef("keep mode: waiting indefinitely for SIGINT/SIGTERM")

		return waitForSignal(cmds)
	}

	verbosef("waiting for placement callback (timeout: %s)", timeout)

	return waitAndCleanup()
}

func waitForWindowAction(timeout time.Duration, resultCh <-chan placeResult) (placeResult, error) {
	sigCh := make(chan os.Signal, 1)

	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
	defer signal.Stop(sigCh)

	timer := time.NewTimer(timeout)
	defer timer.Stop()

	select {
	case result := <-resultCh:
		verbosef("window action callback received: success=%v windowID=%s caption=%s geometry=%s",
			result.Success, result.WindowID, result.Caption, result.Geometry)

		if result.Success {
			return result, nil
		}

		message := strings.TrimSpace(result.Message)
		if message == "" || message == errNoMatchingWindow.Error() {
			return placeResult{}, newExitError(exitCodeNoMatch, errNoMatchingWindow)
		}

		return placeResult{}, &ValidationError{Field: "target", Value: "", Message: message}
	case <-timer.C:
		return placeResult{}, newExitError(
			exitCodeLoadFailed,
			fmt.Errorf("window action timed out after %s (%w)", timeout, errNoMatchingWindow),
		)
	case sig := <-sigCh:
		switch sig {
		case syscall.SIGINT:
			return placeResult{}, newExitError(exitCodeInterrupted, errInterruptedBySIGINT)
		case syscall.SIGTERM:
			return placeResult{}, newExitError(exitCodeTerminated, errInterruptedBySIGTERM)
		default:
			return placeResult{}, newExitError(
				exitCodeTerminated,
				fmt.Errorf("%w %v", errInterruptedBySignal, sig),
			)
		}
	}
}

func runWindowsSearch(cmd *cobra.Command, args []string) error {
	cfg, err := parseWindowSearchConfig()
	if err != nil {
		return err
	}

	defer removeTempDirWarn(cfg.TempDir)

	conn, err := dbus.ConnectSessionBus()
	if err != nil {
		return newExitError(
			exitCodeDBusFailure,
			fmt.Errorf("cannot connect to session D-Bus: %w", err),
		)
	}

	defer closeDBusConnWarn(conn)

	recv, serviceName, err := initCaptureCallback(conn)
	if err != nil {
		return err
	}

	if err := writeWindowSearchJSFile(cfg, serviceName); err != nil {
		return err
	}

	scriptPath, err := loadWindowScriptPath(conn, cfg.JSFile, cfg.ScriptName)
	if err != nil {
		return err
	}

	defer unloadScript(conn, cfg.ScriptName)

	if err := runScript(conn, cfg.ScriptName, scriptPath); err != nil {
		return newExitError(exitCodeLoadFailed, err)
	}

	payload, err := waitForCapturePayload(recv.ch, cfg.Timeout)
	if err != nil {
		return err
	}

	return printWindowSearchPayload(payload, cfg.JSONOutput, cfg.FullOutput)
}

func runWindowsAction(action string) error {
	cfg, err := parseWindowActionConfig(action)
	if err != nil {
		return err
	}

	defer removeTempDirWarn(cfg.TempDir)

	conn, err := dbus.ConnectSessionBus()
	if err != nil {
		return newExitError(
			exitCodeDBusFailure,
			fmt.Errorf("cannot connect to session D-Bus: %w", err),
		)
	}

	defer closeDBusConnWarn(conn)

	recv, callbackService, err := initPlaceCallback(conn)
	if err != nil {
		return err
	}

	if err := writeWindowActionJSFile(cfg, callbackService); err != nil {
		return err
	}

	scriptPath, err := loadWindowScriptPath(conn, cfg.JSFile, cfg.ScriptName)
	if err != nil {
		return err
	}

	defer unloadScript(conn, cfg.ScriptName)

	if err := runScript(conn, cfg.ScriptName, scriptPath); err != nil {
		return newExitError(exitCodeLoadFailed, err)
	}

	result, err := waitForWindowAction(cfg.Timeout, recv.ch)
	if err != nil {
		return err
	}

	return printActionSuccess(result, "window action completed")
}

func runGeneratedActionScript(
	scriptName string,
	jsFile string,
	timeout time.Duration,
	render func(callbackService string) string,
) (placeResult, error) {
	conn, err := dbus.ConnectSessionBus()
	if err != nil {
		return placeResult{}, newExitError(
			exitCodeDBusFailure,
			fmt.Errorf("cannot connect to session D-Bus: %w", err),
		)
	}

	defer closeDBusConnWarn(conn)

	recv, callbackService, err := initPlaceCallback(conn)
	if err != nil {
		return placeResult{}, err
	}

	if err := os.WriteFile(jsFile, []byte(render(callbackService)), 0o600); err != nil {
		return placeResult{}, fmt.Errorf("write generated action JS file %q: %w", jsFile, err)
	}

	scriptPath, err := loadWindowScriptPath(conn, jsFile, scriptName)
	if err != nil {
		return placeResult{}, err
	}

	defer unloadScript(conn, scriptName)

	if err := runScript(conn, scriptName, scriptPath); err != nil {
		return placeResult{}, newExitError(exitCodeLoadFailed, err)
	}

	return waitForWindowAction(timeout, recv.ch)
}

func runGeneratedCaptureScript(
	prefix string,
	timeout time.Duration,
	render func(scriptName, serviceName string) string,
) (string, error) {
	scriptName := fmt.Sprintf("kwinl-%s-%d-%s", prefix, os.Getpid(), generateRandomSuffix())

	tempDir, err := os.MkdirTemp("", "kwinl-"+prefix+"-*")
	if err != nil {
		return "", fmt.Errorf("failed to create temp dir: %w", err)
	}

	defer removeTempDirWarn(tempDir)

	conn, err := dbus.ConnectSessionBus()
	if err != nil {
		return "", newExitError(
			exitCodeDBusFailure,
			fmt.Errorf("cannot connect to session D-Bus: %w", err),
		)
	}

	defer closeDBusConnWarn(conn)

	recv, serviceName, err := initCaptureCallback(conn)
	if err != nil {
		return "", err
	}

	jsFile := filepath.Join(tempDir, scriptName+".js")
	if err := os.WriteFile(jsFile, []byte(render(scriptName, serviceName)), 0o600); err != nil {
		return "", fmt.Errorf("write generated capture JS file %q: %w", jsFile, err)
	}

	scriptPath, err := loadWindowScriptPath(conn, jsFile, scriptName)
	if err != nil {
		return "", err
	}

	defer unloadScript(conn, scriptName)

	if err := runScript(conn, scriptName, scriptPath); err != nil {
		return "", newExitError(exitCodeLoadFailed, err)
	}

	return waitForCapturePayload(recv.ch, timeout)
}

func runWindowsGeometry(mode windowGeometryMode) error {
	cfg, err := parseWindowGeometryConfig(mode)
	if err != nil {
		return err
	}

	defer removeTempDirWarn(cfg.TempDir)

	result, err := runGeneratedActionScript(
		cfg.ScriptName,
		cfg.JSFile,
		cfg.Timeout,
		func(callbackService string) string {
			return generateWindowGeometryJS(jsWindowGeometryConfig{
				ScriptName:      cfg.ScriptName,
				Selector:        cfg.Selector,
				Mode:            cfg.Mode,
				All:             cfg.All,
				Verbose:         verboseFlag,
				CallbackService: callbackService,
				CallbackToken:   cfg.ScriptName,
				Point:           cfg.Point,
				Size:            cfg.Size,
				Geom:            cfg.Geom,
			})
		},
	)
	if err != nil {
		return err
	}

	return printActionSuccess(result, "window geometry updated")
}

func printActionSuccess(result placeResult, fallback string) error {
	message := strings.TrimSpace(result.Message)
	if message == "" {
		message = fallback
	}

	_, err := fmt.Fprintf(os.Stdout, "✓ %s\n", message)
	if err != nil {
		return fmt.Errorf("write action confirmation: %w", err)
	}

	return nil
}

func parseWindowSelector(allowEmpty bool) (windowSelector, error) {
	selector := windowSelector{
		ID:      strings.TrimSpace(windowIDFlag),
		App:     strings.TrimSpace(windowAppFlag),
		Match:   strings.TrimSpace(windowMatchFlag),
		Class:   strings.TrimSpace(windowClassFlag),
		Desktop: strings.TrimSpace(windowDesktopFlag),
		Monitor: strings.TrimSpace(windowMonitorFlag),
		States:  normalizeWindowStates(windowStateFlags),
		Any:     windowAnyFlag,
		Limit:   windowLimitFlag,
	}

	if selector.Limit < 0 {
		return windowSelector{}, &ValidationError{
			Field:   "limit",
			Value:   strconv.Itoa(selector.Limit),
			Message: "must be >= 0",
		}
	}

	if !allowEmpty && !selector.HasSelectors() {
		return windowSelector{}, &ValidationError{
			Field:   "window",
			Value:   "",
			Message: "at least one selector is required",
		}
	}

	if err := validateWindowRegexSelector("match", selector.Match); err != nil {
		return windowSelector{}, err
	}

	if err := validateWindowRegexSelector("class", selector.Class); err != nil {
		return windowSelector{}, err
	}

	if err := validateWindowStates(selector.States); err != nil {
		return windowSelector{}, err
	}

	return selector, nil
}

func (s windowSelector) HasSelectors() bool {
	return s.ID != "" ||
		s.App != "" ||
		s.Match != "" ||
		s.Class != "" ||
		s.Desktop != "" ||
		s.Monitor != "" ||
		len(s.States) > 0
}

func normalizeWindowStates(states []string) []string {
	normalized := make([]string, 0, len(states))
	seen := map[string]bool{}

	for _, state := range states {
		key := strings.TrimSpace(strings.ToLower(state))
		if key == "" || seen[key] {
			continue
		}

		seen[key] = true
		normalized = append(normalized, key)
	}

	return normalized
}

func validateRegexEscapes(pattern string) error {
	inClass := false

	for _, loc := range regexTokenRE.FindAllStringIndex(pattern, -1) {
		escape := pattern[loc[0]:loc[1]]
		switch escape {
		case "[":
			inClass = true
		case "]":
			inClass = false
		default:
			char, _ := utf8.DecodeRuneInString(escape[1:])
			if !strings.ContainsRune(`\^$.*+?()[]{}|/-bBcdDsSwWfnrtvuxkpP0123456789`, char) ||
				(escape == `\-` && !inClass) ||
				(escape == `\0` && loc[1] < len(pattern) && pattern[loc[1]] >= '0' && pattern[loc[1]] <= '9') {
				return &ValidationError{
					Field:   "regex escape",
					Value:   escape,
					Message: "unsupported in Unicode mode",
				}
			}
		}
	}

	return nil
}

func validateRegex(pattern string) error {
	if err := validateRegexEscapes(pattern); err != nil {
		return err
	}

	vm := goja.New()

	_, err := vm.New(vm.Get("RegExp"), vm.ToValue(pattern), vm.ToValue("u"))
	if err != nil {
		return fmt.Errorf("compile ECMAScript regex: %w", err)
	}

	return nil
}

func validateWindowRegexSelector(field string, value string) error {
	if value == "" {
		return nil
	}

	if err := validateRegex(value); err != nil {
		return &ValidationError{
			Field:   field,
			Value:   value,
			Message: "invalid regex: " + err.Error(),
		}
	}

	return nil
}

func validateWindowStates(states []string) error {
	validStates := []string{"minimized", "fullscreen", "keep-above", "keep-below", "all-desktops"}
	for _, state := range states {
		if !slices.Contains(validStates, state) {
			return &ValidationError{
				Field:   "state",
				Value:   state,
				Message: "valid states: " + strings.Join(validStates, ", "),
			}
		}
	}

	return nil
}

func parseWindowSearchConfig() (windowSearchConfig, error) {
	selector, err := parseWindowSelector(true)
	if err != nil {
		return windowSearchConfig{}, err
	}

	timeout, err := parseTimeout(windowTimeoutFlag)
	if err != nil {
		return windowSearchConfig{}, err
	}

	scriptName := fmt.Sprintf("kwinl-windows-search-%d-%s", os.Getpid(), generateRandomSuffix())

	tempDir, err := os.MkdirTemp("", "kwinl-windows-search-*")
	if err != nil {
		return windowSearchConfig{}, fmt.Errorf("failed to create temp dir: %w", err)
	}

	return windowSearchConfig{
		Selector:   selector,
		Timeout:    timeout,
		JSONOutput: windowJSONFlag,
		FullOutput: windowFullFlag,
		ScriptName: scriptName,
		TempDir:    tempDir,
		JSFile:     filepath.Join(tempDir, scriptName+".js"),
	}, nil
}

func parseWindowActionConfig(action string) (windowActionConfig, error) {
	if !slices.Contains(validWindowActions, action) {
		return windowActionConfig{}, &ValidationError{
			Field:   "action",
			Value:   action,
			Message: "valid actions: " + strings.Join(validWindowActions, ", "),
		}
	}

	selector, err := parseWindowSelector(false)
	if err != nil {
		return windowActionConfig{}, err
	}

	if err := validateWindowLimitForMutation(selector); err != nil {
		return windowActionConfig{}, err
	}

	timeout, err := parseTimeout(windowTimeoutFlag)
	if err != nil {
		return windowActionConfig{}, err
	}

	scriptName := fmt.Sprintf("kwinl-windows-%s-%d-%s", action, os.Getpid(), generateRandomSuffix())

	tempDir, err := os.MkdirTemp("", "kwinl-windows-action-*")
	if err != nil {
		return windowActionConfig{}, fmt.Errorf("failed to create temp dir: %w", err)
	}

	return windowActionConfig{
		Selector:   selector,
		Action:     action,
		All:        windowAllFlag,
		Timeout:    timeout,
		ScriptName: scriptName,
		TempDir:    tempDir,
		JSFile:     filepath.Join(tempDir, scriptName+".js"),
	}, nil
}

func validateWindowLimitForMutation(selector windowSelector) error {
	if selector.Limit > 0 && !windowAllFlag {
		return &ValidationError{
			Field:   "limit",
			Value:   strconv.Itoa(selector.Limit),
			Message: "requires --all",
		}
	}

	return nil
}

func parseWindowGeometryConfig(mode windowGeometryMode) (windowGeometryConfig, error) {
	selector, err := parseWindowSelector(false)
	if err != nil {
		return windowGeometryConfig{}, err
	}

	if err := validateWindowLimitForMutation(selector); err != nil {
		return windowGeometryConfig{}, err
	}

	timeout, err := parseTimeout(windowTimeoutFlag)
	if err != nil {
		return windowGeometryConfig{}, err
	}

	cfg := windowGeometryConfig{
		Selector: selector,
		Mode:     mode,
		All:      windowAllFlag,
		Timeout:  timeout,
		Point: pointGeometry{
			X: GeomValue{Value: 0, Percent: false},
			Y: GeomValue{Value: 0, Percent: false},
		},
		Size: sizeGeometry{
			W: GeomValue{Value: 0, Percent: false},
			H: GeomValue{Value: 0, Percent: false},
		},
		Geom: ParsedGeometry{
			X: GeomValue{Value: 0, Percent: false},
			Y: GeomValue{Value: 0, Percent: false},
			W: GeomValue{Value: 0, Percent: false},
			H: GeomValue{Value: 0, Percent: false},
		},
		ScriptName: "",
		TempDir:    "",
		JSFile:     "",
	}

	switch mode {
	case windowGeometryModeMove:
		cfg.Point, err = parsePointGeometry(windowPosFlag, "pos")
	case windowGeometryModeResize:
		cfg.Size, err = parseSizeGeometry(windowSizeFlag, "size")
	case windowGeometryModeSet:
		cfg.Geom, err = parseGeom(windowGeomFlag)
	default:
		err = &ValidationError{
			Field:   "geometry",
			Value:   string(mode),
			Message: "unknown geometry mode",
		}
	}

	if err != nil {
		return windowGeometryConfig{}, err
	}

	scriptName := fmt.Sprintf("kwinl-windows-%s-%d-%s", mode, os.Getpid(), generateRandomSuffix())

	tempDir, err := os.MkdirTemp("", "kwinl-windows-geometry-*")
	if err != nil {
		return windowGeometryConfig{}, fmt.Errorf("failed to create temp dir: %w", err)
	}

	cfg.ScriptName = scriptName
	cfg.TempDir = tempDir
	cfg.JSFile = filepath.Join(tempDir, scriptName+".js")

	return cfg, nil
}

func runDesktopsList(cmd *cobra.Command, args []string) error {
	payload, err := runDesktopQuery("list")
	if err != nil {
		return err
	}

	return printDesktopListPayload(payload, desktopJSONFlag, desktopFullFlag)
}

func runDesktopsCurrent(cmd *cobra.Command, args []string) error {
	payload, err := runDesktopQuery("current")
	if err != nil {
		return err
	}

	return printDesktopCurrentPayload(payload, desktopJSONFlag, desktopFullFlag)
}

func runDesktopsCount(cmd *cobra.Command, args []string) error {
	payload, err := runDesktopQuery("count")
	if err != nil {
		return err
	}

	var parsed desktopPayload
	if err := json.Unmarshal([]byte(payload), &parsed); err != nil {
		return fmt.Errorf("parse desktop count payload JSON: %w", err)
	}

	fmt.Println(parsed.Count)

	return nil
}

func runDesktopQuery(mode string) (string, error) {
	timeout, err := parseTimeout(desktopTimeoutFlag)
	if err != nil {
		return "", err
	}

	return runGeneratedCaptureScript(
		"desktops-"+mode,
		timeout,
		func(scriptName, serviceName string) string {
			return generateDesktopQueryJS(scriptName, serviceName, mode, verboseFlag)
		},
	)
}

func runDesktopsSet(cmd *cobra.Command, args []string) error {
	timeout, err := parseTimeout(desktopTimeoutFlag)
	if err != nil {
		return err
	}

	target := strings.TrimSpace(args[0])
	if target == "" {
		return &ValidationError{Field: "desktop", Value: "", Message: "target is required"}
	}

	scriptName := fmt.Sprintf("kwinl-desktops-set-%d-%s", os.Getpid(), generateRandomSuffix())

	tempDir, err := os.MkdirTemp("", "kwinl-desktops-set-*")
	if err != nil {
		return fmt.Errorf("failed to create temp dir: %w", err)
	}

	defer removeTempDirWarn(tempDir)

	jsFile := filepath.Join(tempDir, scriptName+".js")

	result, err := runGeneratedActionScript(
		scriptName,
		jsFile,
		timeout,
		func(callbackService string) string {
			return generateDesktopSetJS(scriptName, callbackService, target, verboseFlag)
		},
	)
	if err != nil {
		return err
	}

	return printActionSuccess(result, "switched desktop")
}

func printDesktopListPayload(payload string, jsonOutput bool, full bool) error {
	var parsed desktopPayload
	if err := json.Unmarshal([]byte(payload), &parsed); err != nil {
		return fmt.Errorf("parse desktop list payload JSON: %w", err)
	}

	if jsonOutput {
		data, err := json.MarshalIndent(parsed, "", "  ")
		if err != nil {
			return fmt.Errorf("marshal desktop list payload JSON: %w", err)
		}

		fmt.Println(string(data))

		return nil
	}

	rows := make([][]string, 0, len(parsed.Desktops))
	for _, desktop := range parsed.Desktops {
		state := "-"
		if desktop.Current {
			state = "current"
		}

		rows = append(rows, []string{strconv.Itoa(desktop.Index), desktop.ID, desktop.Name, state})
	}

	return writeHumanTable(tableRenderOptions{
		columns: []tableColumn{
			{heading: "Index", fixed: true},
			{heading: "ID", fixed: true, wrap: wrapIdentifier},
			{heading: "Name", minWidth: 16, wrap: wrapText},
			{heading: "State", fixed: true},
		},
		rows:         rows,
		emptyMessage: "No virtual desktops found.",
		full:         full,
	})
}

func printDesktopCurrentPayload(payload string, jsonOutput bool, full bool) error {
	var parsed desktopPayload
	if err := json.Unmarshal([]byte(payload), &parsed); err != nil {
		return fmt.Errorf("parse current desktop payload JSON: %w", err)
	}

	if jsonOutput {
		data, err := json.MarshalIndent(parsed, "", "  ")
		if err != nil {
			return fmt.Errorf("marshal current desktop payload JSON: %w", err)
		}

		fmt.Println(string(data))

		return nil
	}

	if parsed.Current == nil {
		return newExitError(exitCodeLoadFailed, errNoCurrentDesktop)
	}

	return writeHumanTable(tableRenderOptions{
		columns: []tableColumn{
			{heading: "Index", fixed: true},
			{heading: "ID", fixed: true, wrap: wrapIdentifier},
			{heading: "Name", minWidth: 16, wrap: wrapText},
		},
		rows: [][]string{
			{strconv.Itoa(parsed.Current.Index), parsed.Current.ID, parsed.Current.Name},
		},
		full: full,
	})
}

func runMouseLocation(cmd *cobra.Command, args []string) error {
	timeout, err := parseTimeout(mouseTimeoutFlag)
	if err != nil {
		return err
	}

	payload, err := runGeneratedCaptureScript(
		"mouse-location",
		timeout,
		func(scriptName, serviceName string) string {
			return generateMouseLocationJS(scriptName, serviceName, verboseFlag)
		},
	)
	if err != nil {
		return err
	}

	return printMouseLocationPayload(payload, mouseJSONFlag, mouseFullFlag)
}

func runMouseHoveredWindow(cmd *cobra.Command, args []string) error {
	timeout, err := parseTimeout(mouseTimeoutFlag)
	if err != nil {
		return err
	}

	payload, err := runGeneratedCaptureScript(
		"mouse-hovered-window",
		timeout,
		func(scriptName, serviceName string) string {
			return generateMouseHoveredWindowJS(scriptName, serviceName, mouseAllFlag, verboseFlag)
		},
	)
	if err != nil {
		return err
	}

	return printHoveredWindowPayload(payload, mouseJSONFlag, mouseFullFlag)
}

func printMouseLocationPayload(payload string, jsonOutput bool, full bool) error {
	var parsed mouseLocationPayload
	if err := json.Unmarshal([]byte(payload), &parsed); err != nil {
		return fmt.Errorf("parse mouse location payload JSON: %w", err)
	}

	if jsonOutput {
		data, err := json.MarshalIndent(parsed, "", "  ")
		if err != nil {
			return fmt.Errorf("marshal mouse location payload JSON: %w", err)
		}

		fmt.Println(string(data))

		return nil
	}

	return writeHumanTable(tableRenderOptions{
		columns: []tableColumn{
			{heading: "X", fixed: true},
			{heading: "Y", fixed: true},
			{heading: "Monitor", minWidth: 10, wrap: wrapIdentifier},
		},
		rows: [][]string{{strconv.Itoa(parsed.X), strconv.Itoa(parsed.Y), parsed.Monitor}},
		full: full,
	})
}

func printHoveredWindowPayload(payload string, jsonOutput bool, full bool) error {
	var parsed windowSearchPayload
	if err := json.Unmarshal([]byte(payload), &parsed); err != nil {
		return fmt.Errorf("parse hovered window payload JSON: %w", err)
	}

	if len(parsed.Windows) == 0 {
		return newExitError(exitCodeNoMatch, errNoMatchingWindow)
	}

	return printWindowSearchPayload(payload, jsonOutput, full)
}

func runMouseClick(buttonOverride string) error {
	button := strings.TrimSpace(buttonOverride)
	if button == "" {
		button = strings.TrimSpace(mouseButtonFlag)
	}

	if err := validateMouseButton(button); err != nil {
		return err
	}

	repeat, err := parseMouseRepeat(mouseRepeatFlag)
	if err != nil {
		return err
	}

	point, hasPoint, err := parseOptionalMousePoint(mouseAtFlag)
	if err != nil {
		return err
	}

	backend, err := resolveMouseClickBackend(mouseBackendFlag, exec.LookPath)
	if err != nil {
		return err
	}

	commands := buildMouseClickCommands(
		backend,
		button,
		repeat,
		optionalMousePoint(point, hasPoint),
	)

	if err := runExternalCommands(commands); err != nil {
		return err
	}

	_, err = fmt.Fprintf(
		os.Stdout,
		"✓ clicked %s button %d time(s) with %s\n",
		button,
		repeat,
		backend,
	)
	if err != nil {
		return fmt.Errorf("write click confirmation: %w", err)
	}

	return nil
}

func runMouseScroll(cmd *cobra.Command, args []string) error {
	amount := mouseScrollAmountFlag
	if amount == 0 {
		return &ValidationError{Field: "amount", Value: "0", Message: "must not be 0"}
	}

	point, hasPoint, err := parseOptionalMousePoint(mouseAtFlag)
	if err != nil {
		return err
	}

	backend, err := resolveMouseScrollBackend(mouseBackendFlag, exec.LookPath)
	if err != nil {
		return err
	}

	commands := buildMouseScrollCommands(backend, amount, optionalMousePoint(point, hasPoint))

	if err := runExternalCommands(commands); err != nil {
		return err
	}

	_, err = fmt.Fprintf(os.Stdout, "✓ scrolled %d tick(s) with %s\n", amount, backend)
	if err != nil {
		return fmt.Errorf("write scroll confirmation: %w", err)
	}

	return nil
}

func validateMouseButton(button string) error {
	switch button {
	case "left", "right", "middle":
		return nil
	default:
		return &ValidationError{
			Field:   "button",
			Value:   button,
			Message: "valid buttons: left, right, middle",
		}
	}
}

func parseMouseRepeat(repeat int) (int, error) {
	if repeat <= 0 {
		return 0, &ValidationError{
			Field:   "repeat",
			Value:   strconv.Itoa(repeat),
			Message: "must be greater than 0",
		}
	}

	return repeat, nil
}

func parseOptionalMousePoint(value string) (mousePoint, bool, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return mousePoint{X: 0, Y: 0}, false, nil
	}

	parts := strings.Split(value, ",")
	if len(parts) != 2 {
		return mousePoint{X: 0, Y: 0}, false, &ValidationError{
			Field:   "at",
			Value:   value,
			Message: "expected x,y (2 comma-separated integer values)",
		}
	}

	x, err := strconv.Atoi(strings.TrimSpace(parts[0]))
	if err != nil {
		return mousePoint{
			X: 0,
			Y: 0,
		}, false, &ValidationError{
			Field:   "at",
			Value:   value,
			Message: "x must be an integer",
		}
	}

	y, err := strconv.Atoi(strings.TrimSpace(parts[1]))
	if err != nil {
		return mousePoint{
			X: 0,
			Y: 0,
		}, false, &ValidationError{
			Field:   "at",
			Value:   value,
			Message: "y must be an integer",
		}
	}

	return mousePoint{X: x, Y: y}, true, nil
}

func optionalMousePoint(point mousePoint, ok bool) *mousePoint {
	if !ok {
		return nil
	}

	return &point
}

func resolveMouseClickBackend(
	requested string,
	lookPath func(string) (string, error),
) (string, error) {
	switch strings.TrimSpace(requested) {
	case "", mouseBackendAuto:
		ydotoolErr := validateYdotoolBackend(lookPath)
		if ydotoolErr == nil {
			return mouseBackendYdotool, nil
		}

		xdotoolErr := validateXdotoolBackend(lookPath)
		if xdotoolErr == nil {
			return mouseBackendXdotool, nil
		}

		return "", newExitError(exitCodeLaunchFailed, fmt.Errorf(
			"%w: ydotool: %w; xdotool: %w",
			errNoMouseInputBackend,
			ydotoolErr,
			xdotoolErr,
		))
	case mouseBackendYdotool:
		if err := validateYdotoolBackend(lookPath); err != nil {
			return "", newExitError(exitCodeLaunchFailed, err)
		}

		return mouseBackendYdotool, nil
	case mouseBackendXdotool:
		if err := validateXdotoolBackend(lookPath); err != nil {
			return "", newExitError(exitCodeLaunchFailed, err)
		}

		return mouseBackendXdotool, nil
	default:
		return "", &ValidationError{
			Field:   "backend",
			Value:   requested,
			Message: "valid backends: auto, ydotool, xdotool",
		}
	}
}

func resolveMouseScrollBackend(
	requested string,
	lookPath func(string) (string, error),
) (string, error) {
	switch strings.TrimSpace(requested) {
	case "", mouseBackendAuto:
		ydotoolErr := validateYdotoolBackend(lookPath)
		if ydotoolErr == nil {
			return mouseBackendYdotool, nil
		}

		xdotoolErr := validateXdotoolBackend(lookPath)
		if xdotoolErr == nil {
			return mouseBackendXdotool, nil
		}

		return "", newExitError(exitCodeLaunchFailed, fmt.Errorf(
			"%w: ydotool: %w; xdotool: %w",
			errNoMouseInputBackend,
			ydotoolErr,
			xdotoolErr,
		))
	case mouseBackendYdotool:
		if err := validateYdotoolBackend(lookPath); err != nil {
			return "", newExitError(exitCodeLaunchFailed, err)
		}

		return mouseBackendYdotool, nil
	case mouseBackendXdotool:
		if err := validateXdotoolBackend(lookPath); err != nil {
			return "", newExitError(exitCodeLaunchFailed, err)
		}

		return mouseBackendXdotool, nil
	default:
		return "", &ValidationError{
			Field:   "backend",
			Value:   requested,
			Message: "valid backends: auto, ydotool, xdotool",
		}
	}
}

func validateYdotoolBackend(lookPath func(string) (string, error)) error {
	if _, err := lookPath(mouseBackendYdotool); err != nil {
		return fmt.Errorf("ydotool not found: %w", err)
	}

	socketPath, err := ydotoolSocketPath()
	if err != nil {
		return err
	}

	dialer := new(net.Dialer)
	dialer.Timeout = 250 * time.Millisecond

	conn, err := dialer.DialContext(context.Background(), "unixgram", socketPath)
	if err != nil {
		return fmt.Errorf("ydotool daemon is unavailable at %s: %w", socketPath, err)
	}

	if err := conn.Close(); err != nil {
		return fmt.Errorf("close ydotool daemon socket: %w", err)
	}

	return nil
}

func ydotoolSocketPath() (string, error) {
	if socketPath := strings.TrimSpace(os.Getenv("YDOTOOL_SOCKET")); socketPath != "" {
		return socketPath, nil
	}

	runtimeDir := strings.TrimSpace(os.Getenv("XDG_RUNTIME_DIR"))
	if runtimeDir == "" {
		return "", errYdotoolSocketLocation
	}

	return filepath.Join(runtimeDir, ".ydotool_socket"), nil
}

func validateXdotoolBackend(lookPath func(string) (string, error)) error {
	if strings.TrimSpace(os.Getenv("WAYLAND_DISPLAY")) != "" {
		return errXdotoolOnWayland
	}

	if strings.TrimSpace(os.Getenv("DISPLAY")) == "" {
		return errXdotoolWithoutDisplay
	}

	if _, err := lookPath(mouseBackendXdotool); err != nil {
		return fmt.Errorf("xdotool not found: %w", err)
	}

	return nil
}

func buildMouseClickCommands(
	backend string,
	button string,
	repeat int,
	point *mousePoint,
) []externalCommand {
	commands := mouseMoveCommands(backend, point)
	switch backend {
	case mouseBackendYdotool:
		commands = append(commands, externalCommand{
			Name: mouseBackendYdotool,
			Args: []string{"click", "--repeat", strconv.Itoa(repeat), ydotoolButtonCode(button)},
		})
	case mouseBackendXdotool:
		commands = append(commands, externalCommand{
			Name: mouseBackendXdotool,
			Args: []string{"click", "--repeat", strconv.Itoa(repeat), xdotoolButtonCode(button)},
		})
	}

	return commands
}

func buildMouseScrollCommands(backend string, amount int, point *mousePoint) []externalCommand {
	commands := mouseMoveCommands(backend, point)

	switch backend {
	case mouseBackendYdotool:
		wheelAmount := strconv.Itoa(amount)
		if amount > 0 {
			wheelAmount = "-" + wheelAmount
		} else {
			wheelAmount = strings.TrimPrefix(wheelAmount, "-")
		}

		commands = append(commands, externalCommand{
			Name: mouseBackendYdotool,
			Args: []string{"mousemove", "--wheel", "--", "0", wheelAmount},
		})
	case mouseBackendXdotool:
		button := "5"

		repeat := strconv.Itoa(amount)
		if amount < 0 {
			button = "4"
			repeat = strings.TrimPrefix(repeat, "-")
		}

		commands = append(commands, externalCommand{
			Name: mouseBackendXdotool,
			Args: []string{"click", "--repeat", repeat, button},
		})
	}

	return commands
}

func mouseMoveCommands(backend string, point *mousePoint) []externalCommand {
	if point == nil {
		return nil
	}

	x := strconv.Itoa(point.X)
	y := strconv.Itoa(point.Y)

	switch backend {
	case mouseBackendYdotool:
		return []externalCommand{
			{Name: mouseBackendYdotool, Args: []string{"mousemove", "--absolute", x, y}},
		}
	case mouseBackendXdotool:
		return []externalCommand{{Name: mouseBackendXdotool, Args: []string{"mousemove", x, y}}}
	default:
		return nil
	}
}

func ydotoolButtonCode(button string) string {
	switch button {
	case "left":
		return "0xC0"
	case "right":
		return "0xC1"
	case "middle":
		return "0xC2"
	default:
		return ""
	}
}

func xdotoolButtonCode(button string) string {
	switch button {
	case "left":
		return "1"
	case "middle":
		return "2"
	case "right":
		return "3"
	default:
		return ""
	}
}

func runExternalCommands(commands []externalCommand) error {
	for _, command := range commands {
		//nolint:noctx // Short-lived local input tools do not need request-scoped cancellation.
		cmd := exec.Command(command.Name, command.Args...)
		cmd.Stdout = os.Stderr

		cmd.Stderr = os.Stderr
		if err := cmd.Run(); err != nil {
			return newExitError(exitCodeLaunchFailed, fmt.Errorf("run %s: %w", command.Name, err))
		}
	}

	return nil
}

func loadWindowScriptPath(conn *dbus.Conn, jsFile string, scriptName string) (string, error) {
	scriptPath, err := loadScript(conn, jsFile, scriptName)
	if err == nil {
		return scriptPath, nil
	}

	if warning, ok := errors.AsType[*ScriptPathError](err); ok {
		log.Printf("warning: %v", warning)
		return scriptPath, nil
	}

	return "", newExitError(exitCodeLoadFailed, fmt.Errorf("loadScript failed: %w", err))
}

func writeWindowSearchJSFile(cfg windowSearchConfig, serviceName string) error {
	js := generateWindowSearchJS(jsWindowSearchConfig{
		ScriptName: cfg.ScriptName,
		Selector:   cfg.Selector,
		Verbose:    verboseFlag,
		Service:    serviceName,
	})

	if err := os.WriteFile(cfg.JSFile, []byte(js), 0o600); err != nil {
		return fmt.Errorf("write window search JS file %q: %w", cfg.JSFile, err)
	}

	return nil
}

func writeWindowActionJSFile(cfg windowActionConfig, callbackService string) error {
	js := generateWindowActionJS(jsWindowActionConfig{
		ScriptName:      cfg.ScriptName,
		Selector:        cfg.Selector,
		Action:          cfg.Action,
		All:             cfg.All,
		Verbose:         verboseFlag,
		CallbackService: callbackService,
		CallbackToken:   cfg.ScriptName,
	})

	if err := os.WriteFile(cfg.JSFile, []byte(js), 0o600); err != nil {
		return fmt.Errorf("write window action JS file %q: %w", cfg.JSFile, err)
	}

	return nil
}

func printWindowSearchPayload(payload string, jsonOutput bool, full bool) error {
	var parsed windowSearchPayload
	if err := json.Unmarshal([]byte(payload), &parsed); err != nil {
		return fmt.Errorf("parse window search payload JSON: %w", err)
	}

	if jsonOutput {
		data, err := json.MarshalIndent(parsed, "", "  ")
		if err != nil {
			return fmt.Errorf("marshal window search payload JSON: %w", err)
		}

		fmt.Println(string(data))

		return nil
	}

	rows := make([][]string, 0, len(parsed.Windows))
	for _, window := range parsed.Windows {
		rows = append(rows, []string{
			window.ID,
			window.App,
			window.Caption,
			window.Geometry,
			window.Monitor,
			window.Desktop,
			windowStateString(window),
		})
	}

	return writeHumanTable(tableRenderOptions{
		columns: []tableColumn{
			{heading: "ID", fixed: true, wrap: wrapIdentifier},
			{heading: "App", minWidth: 16, wrap: wrapIdentifier},
			{heading: "Title", minWidth: 20, wrap: wrapText},
			{heading: "Geometry", fixed: true, wrap: wrapIdentifier},
			{heading: "Monitor", minWidth: 10, wrap: wrapIdentifier},
			{heading: "Desktop", fixed: true, wrap: wrapIdentifier},
			{heading: "States", fixed: true, wrap: wrapIdentifier},
		},
		rows:         rows,
		emptyMessage: "No windows found.",
		full:         full,
	})
}

func terminalWidth(f *os.File) int {
	if f != nil {
		if w, _, err := term.GetSize(int(f.Fd())); err == nil && w > 0 {
			return w
		}
	}

	if cols := os.Getenv("COLUMNS"); cols != "" {
		if w, err := strconv.Atoi(cols); err == nil && w > 0 {
			return w
		}
	}

	return 120
}

func newTableWriter() prettytable.Writer {
	writer := prettytable.NewWriter()
	style := prettytable.StyleDefault
	style.Box.PaddingLeft = ""
	style.Box.PaddingRight = "  "
	style.Format.Header = text.FormatDefault
	style.Options = prettytable.OptionsNoBordersAndSeparators
	writer.SetStyle(style)

	return writer
}

func renderTable(opts tableRenderOptions) string {
	if len(opts.rows) == 0 {
		if opts.emptyMessage == "" {
			return ""
		}

		return opts.emptyMessage + "\n"
	}

	maxWidth := opts.width
	if maxWidth <= 0 {
		maxWidth = terminalWidth(os.Stdout)
	}

	if opts.full {
		cols, fits := allocateFullTableColumns(opts.columns, opts.rows, maxWidth)
		if !fits {
			return renderStackedRecords(opts.columns, opts.rows, maxWidth)
		}

		return renderWrappedTable(cols, opts.rows)
	}

	cols := allocateCompactTableColumns(opts.columns, opts.rows, maxWidth)

	return renderCompactTable(cols, opts.rows)
}

func measureNaturalWidths(columns []tableColumn, rows [][]string) []int {
	maxLen := make([]int, len(columns))
	for i, col := range columns {
		maxLen[i] = utf8.RuneCountInString(col.heading)
	}

	for _, row := range rows {
		for i, cell := range row {
			if i < len(maxLen) {
				maxLen[i] = max(maxLen[i], utf8.RuneCountInString(sanitizeTableCell(cell)))
			}
		}
	}

	return maxLen
}

func allocateCompactTableColumns(
	columns []tableColumn,
	rows [][]string,
	maxWidth int,
) []sizedColumn {
	if maxWidth <= 0 {
		maxWidth = 120
	}

	maxLen := measureNaturalWidths(columns, rows)
	fixedTotal := max(0, len(columns)-1) * 2
	totalFlexNeeded := 0

	for i, col := range columns {
		if col.fixed {
			fixedTotal += maxLen[i]
		} else {
			totalFlexNeeded += maxLen[i]
		}
	}

	available := maxWidth - fixedTotal
	out := make([]sizedColumn, len(columns))

	for i, col := range columns {
		if col.fixed {
			out[i] = sizedColumn{heading: col.heading, width: maxLen[i], wrap: col.wrap}
			continue
		}

		headLen := utf8.RuneCountInString(col.heading)
		width := headLen

		if available >= totalFlexNeeded {
			width = maxLen[i]
		} else if available > 0 && totalFlexNeeded > 0 {
			width = min(max(headLen, (available*maxLen[i])/totalFlexNeeded), maxLen[i])
		}

		out[i] = sizedColumn{heading: col.heading, width: width, wrap: col.wrap}
	}

	return out
}

func allocateFullTableColumns(
	columns []tableColumn,
	rows [][]string,
	maxWidth int,
) ([]sizedColumn, bool) {
	if maxWidth <= 0 {
		maxWidth = 120
	}

	maxLen := measureNaturalWidths(columns, rows)
	fixedTotal := max(0, len(columns)-1) * 2
	minFlexTotal := 0
	minWidths := make([]int, len(columns))

	for i, col := range columns {
		headLen := utf8.RuneCountInString(col.heading)
		if col.fixed {
			fixedTotal += maxLen[i]
			minWidths[i] = maxLen[i]
		} else {
			minW := max(headLen, min(maxLen[i], col.minWidth))
			minWidths[i] = minW
			minFlexTotal += minW
		}
	}

	fits := maxWidth >= (fixedTotal + minFlexTotal)
	out := make([]sizedColumn, len(columns))

	if !fits {
		for i, col := range columns {
			out[i] = sizedColumn{heading: col.heading, width: minWidths[i], wrap: col.wrap}
		}

		return out, false
	}

	extra := maxWidth - fixedTotal - minFlexTotal
	totalUnmet := 0

	for i, col := range columns {
		if !col.fixed {
			totalUnmet += maxLen[i] - minWidths[i]
		}
	}

	for i, col := range columns {
		if col.fixed {
			out[i] = sizedColumn{heading: col.heading, width: maxLen[i], wrap: col.wrap}
			continue
		}

		unmet := maxLen[i] - minWidths[i]

		add := 0
		if extra > 0 && totalUnmet > 0 {
			add = min(unmet, (extra*unmet)/totalUnmet)
		}

		out[i] = sizedColumn{heading: col.heading, width: minWidths[i] + add, wrap: col.wrap}
	}

	return out, true
}

func renderCompactTable(columns []sizedColumn, rows [][]string) string {
	writer := newTableWriter()
	header := make(prettytable.Row, len(columns))
	configs := make([]prettytable.ColumnConfig, len(columns))

	for i, col := range columns {
		header[i] = col.heading
		configs[i] = prettytable.ColumnConfig{
			Number:   i + 1,
			WidthMax: col.width,
		}
	}

	writer.SetColumnConfigs(configs)
	writer.AppendHeader(header)

	for _, row := range rows {
		tableRow := make(prettytable.Row, len(columns))
		for i := range columns {
			cell := ""
			if i < len(row) {
				cell = row[i]
			}

			tableRow[i] = truncateText(cell, columns[i].width)
		}

		writer.AppendRow(tableRow)
	}

	writer.SuppressTrailingSpaces()

	rendered := writer.Render()
	if rendered == "" {
		return ""
	}

	lines := strings.Split(rendered, "\n")
	for i, line := range lines {
		lines[i] = strings.TrimRight(line, " ")
	}

	return strings.Join(lines, "\n") + "\n"
}

func renderWrappedTable(columns []sizedColumn, rows [][]string) string {
	writer := newTableWriter()
	header := make(prettytable.Row, len(columns))
	configs := make([]prettytable.ColumnConfig, len(columns))

	for i, col := range columns {
		header[i] = col.heading

		wrapCell := col.wrap
		if wrapCell == nil {
			wrapCell = wrapText
		}

		configs[i] = prettytable.ColumnConfig{
			Number:   i + 1,
			WidthMax: col.width,
			WidthMaxEnforcer: func(value string, maxLen int) string {
				return strings.Join(wrapCell(value, maxLen), "\n")
			},
		}
	}

	writer.SetColumnConfigs(configs)
	writer.AppendHeader(header)

	for _, row := range rows {
		tableRow := make(prettytable.Row, len(columns))
		for i := range columns {
			cell := ""
			if i < len(row) {
				cell = row[i]
			}

			tableRow[i] = sanitizeTableCell(cell)
		}

		writer.AppendRow(tableRow)
	}

	writer.SuppressTrailingSpaces()

	rendered := writer.Render()
	if rendered == "" {
		return ""
	}

	lines := strings.Split(rendered, "\n")
	for i, line := range lines {
		lines[i] = strings.TrimRight(line, " ")
	}

	return strings.Join(lines, "\n") + "\n"
}

func renderStackedRecords(columns []tableColumn, rows [][]string, maxWidth int) string {
	if maxWidth <= 0 {
		maxWidth = 120
	}

	labelWidth := maxLabelWidth(columns)
	labelWidth = min(labelWidth, 24, max(1, maxWidth-4))
	valueWidth := max(1, maxWidth-labelWidth-2)

	var out strings.Builder

	for rowIndex, row := range rows {
		if rowIndex > 0 {
			out.WriteByte('\n')
		}

		writeStackedRecord(&out, columns, row, labelWidth, valueWidth)
	}

	return out.String()
}

func maxLabelWidth(columns []tableColumn) int {
	labelWidth := 0
	for _, col := range columns {
		labelWidth = max(labelWidth, utf8.RuneCountInString(col.heading)+1)
	}

	return labelWidth
}

func writeStackedRecord(
	out *strings.Builder,
	columns []tableColumn,
	row []string,
	labelWidth int,
	valueWidth int,
) {
	for colIndex, col := range columns {
		cell := ""
		if colIndex < len(row) {
			cell = row[colIndex]
		}

		label := truncateText(col.heading+":", labelWidth)

		wrapCell := col.wrap
		if wrapCell == nil {
			wrapCell = wrapText
		}

		lines := wrapCell(cell, valueWidth)
		for lineIndex, line := range lines {
			if lineIndex == 0 {
				fmt.Fprintf(out, "%-*s  %s\n", labelWidth, label, line)
			} else {
				fmt.Fprintf(out, "%*s  %s\n", labelWidth, "", line)
			}
		}
	}
}

func writeHumanTable(opts tableRenderOptions) error {
	rendered := renderTable(opts)
	if rendered == "" {
		return nil
	}

	if _, err := fmt.Fprint(os.Stdout, rendered); err != nil {
		return fmt.Errorf("write table output: %w", err)
	}

	return nil
}

func sanitizeTableCell(value string) string {
	return strings.Join(strings.Fields(value), " ")
}

func truncateText(value string, width int) string {
	value = sanitizeTableCell(value)
	if utf8.RuneCountInString(value) <= width {
		return value
	}

	if width <= 1 {
		return "…"
	}

	runes := []rune(value)

	return string(runes[:width-1]) + "…"
}

func wrapText(value string, width int) []string {
	return wrapDelimitedText(value, width, "")
}

func wrapIdentifier(value string, width int) []string {
	return wrapDelimitedText(value, width, "-_./")
}

func wrapDelimitedText(value string, width int, delimiters string) []string {
	value = sanitizeTableCell(value)
	if value == "" {
		return []string{"-"}
	}

	if width <= 0 {
		return []string{value}
	}

	var lines []string

	for utf8.RuneCountInString(value) > width {
		runes := []rune(value)

		cut := width
		for index := width; index > 0; index-- {
			switch {
			case runes[index-1] == ' ':
				cut = index - 1
			case strings.ContainsRune(delimiters, runes[index-1]):
				cut = index
			default:
				continue
			}

			break
		}

		if cut == 0 {
			cut = width
		}

		lines = append(lines, strings.TrimSpace(string(runes[:cut])))
		value = strings.TrimSpace(string(runes[cut:]))
	}

	if value != "" {
		lines = append(lines, value)
	}

	if len(lines) == 0 {
		return []string{"-"}
	}

	return lines
}

func windowStateString(w windowInfo) string {
	var states []string
	if w.Minimized {
		states = append(states, "minimized")
	}

	if w.KeepAbove {
		states = append(states, "keep-above")
	}

	if w.KeepBelow {
		states = append(states, "keep-below")
	}

	if w.FullScreen {
		states = append(states, "fullscreen")
	}

	if w.OnAllDesktops {
		states = append(states, "all-desktops")
	}

	if len(states) == 0 {
		return "-"
	}

	return strings.Join(states, ",")
}

func parsePlaceCommandFlagValue() ([]string, error) {
	cmdStr := strings.TrimSpace(placeCommandFlag)
	if cmdStr == "" {
		return nil, &CommandError{Reason: "missing --cmd command string"}
	}

	cmdSlice, err := splitCommand(cmdStr)
	if err != nil {
		return nil, &CommandError{Reason: fmt.Sprintf("invalid --cmd value: %v", err)}
	}

	if len(cmdSlice) == 0 {
		return nil, &CommandError{Reason: "command is empty after parsing --cmd"}
	}

	return cmdSlice, nil
}

func validatePlaceSelectorsAndAnchor() error {
	if placeAppFlag == "" && placeMatchFlag == "" {
		return &ValidationError{
			Field:   "app/match",
			Value:   "",
			Message: "at least one of --app or --match is required",
		}
	}

	if placeMatchFlag != "" {
		if err := validateRegex(placeMatchFlag); err != nil {
			return &ValidationError{
				Field:   "match",
				Value:   placeMatchFlag,
				Message: "invalid regex: " + err.Error(),
			}
		}
	}

	if !isValidAnchor(placeAnchorFlag) {
		return &ValidationError{
			Field:   "anchor",
			Value:   placeAnchorFlag,
			Message: "valid anchors: " + strings.Join(validAnchors, ", "),
		}
	}

	if placeKeepAboveFlag && placeKeepBelowFlag {
		return &ValidationError{
			Field:   "keep-above/keep-below",
			Value:   "",
			Message: "--keep-above and --keep-below cannot both be set",
		}
	}

	return nil
}

func parseAndValidatePlace() (Config, error) {
	cmdSlice, err := parsePlaceCommandFlagValue()
	if err != nil {
		return Config{}, err
	}

	if err := validatePlaceSelectorsAndAnchor(); err != nil {
		return Config{}, err
	}

	geom, err := parsePlaceGeom(placeGeomFlag, placeCenteredFlag)
	if err != nil {
		return Config{}, err
	}

	anchor := placeAnchorFlag
	if placeCenteredFlag {
		anchor = "center"
		geom.X = GeomValue{Value: 50, Percent: true}
		geom.Y = GeomValue{Value: 50, Percent: true}
	}

	timeout, err := parseTimeout(placeTimeoutFlag)
	if err != nil {
		return Config{}, err
	}

	scriptName := generateScriptName()

	tempDir, err := os.MkdirTemp("", "kwinl-*")
	if err != nil {
		return Config{}, fmt.Errorf("failed to create temp dir: %w", err)
	}

	jsFile := filepath.Join(tempDir, scriptName+".js")

	return Config{
		App:        placeAppFlag,
		Match:      placeMatchFlag,
		Geom:       geom,
		Anchor:     anchor,
		Monitor:    placeMonitorFlag,
		Desktop:    placeDesktopFlag,
		Pinned:     placePinnedFlag,
		Minimized:  placeMinimizedFlag,
		KeepAbove:  placeKeepAboveFlag,
		KeepBelow:  placeKeepBelowFlag,
		Timeout:    timeout,
		Cmd:        cmdSlice,
		ScriptName: scriptName,
		ScriptPath: "",
		TempDir:    tempDir,
		JSFile:     jsFile,
	}, nil
}

func runLaunch(cmd *cobra.Command, args []string) error {
	template, err := parseLaunchTemplateInput(args, cmd.InOrStdin())
	if err != nil {
		return err
	}

	return runLaunchFromTemplate(template)
}

func runLayoutsList(cmd *cobra.Command, args []string) error {
	layoutsDir, err := ensureLayoutsDir()
	if err != nil {
		return err
	}

	layouts, err := collectLayoutFiles(layoutsDir)
	if err != nil {
		return fmt.Errorf("failed to list layouts in %q: %w", layoutsDir, err)
	}

	items := formatLayoutList(layouts)

	rows := make([][]string, 0, len(items))
	for _, item := range items {
		rows = append(rows, []string{item})
	}

	if layoutsJSONFlag {
		data, err := json.MarshalIndent(map[string][]string{"layouts": items}, "", "  ")
		if err != nil {
			return fmt.Errorf("marshal layouts list JSON: %w", err)
		}

		fmt.Println(string(data))

		return nil
	}

	return writeHumanTable(tableRenderOptions{
		columns: []tableColumn{
			{heading: "Layout", minWidth: 16, wrap: wrapIdentifier},
		},
		rows:         rows,
		emptyMessage: "No saved layouts found.",
		full:         layoutsFullFlag,
	})
}

func runLayoutsRemove(cmd *cobra.Command, args []string) error {
	layout, err := resolveLayoutByName(args[0])
	if err != nil {
		return err
	}

	if err := os.Remove(layout.Path); err != nil {
		return fmt.Errorf("failed to remove layout %q: %w", layout.File, err)
	}

	fmt.Printf("✓ removed %s\n", layout.File)

	return nil
}

func runLayoutsLaunch(cmd *cobra.Command, args []string) error {
	layout, err := resolveLayoutByName(args[0])
	if err != nil {
		return err
	}

	return runLaunchFromTemplatePath(layout.Path)
}

func runLaunchFromTemplatePath(templatePath string) error {
	template, err := parseTemplate(templatePath)
	if err != nil {
		return err
	}

	return runLaunchFromTemplate(template)
}

func runLaunchFromTemplate(template Template) error {
	if err := validateTemplate(template); err != nil {
		return err
	}

	timeout, err := determineLaunchTimeout(template)
	if err != nil {
		return err
	}

	tempDir, err := os.MkdirTemp("", "kwinl-launch-*")
	if err != nil {
		return fmt.Errorf("failed to create temp dir: %w", err)
	}

	defer removeTempDirWarn(tempDir)

	conn, err := dbus.ConnectSessionBus()
	if err != nil {
		return newExitError(
			exitCodeDBusFailure,
			fmt.Errorf("cannot connect to session D-Bus: %w", err),
		)
	}

	defer closeDBusConnWarn(conn)

	recv, callbackService, err := initLaunchCallback(conn, len(template.Presets))
	if err != nil {
		return err
	}

	var (
		scriptNames []string
		cmdProcs    []*exec.Cmd
	)

	launchPhaseComplete := false

	defer func() {
		unloadAllScripts(conn, scriptNames)

		if !launchPhaseComplete {
			cleanupStartedCommands(cmdProcs)
		}
	}()

	scriptNames, cmdProcs, err = launchTemplatePresets(
		conn,
		recv.ch,
		template.Presets,
		tempDir,
		callbackService,
		timeout,
	)
	if err != nil {
		return err
	}

	launchPhaseComplete = true

	fmt.Printf("✓ launched %d preset(s)\n", len(template.Presets))

	return nil
}

func writeLaunchPresetJSFile(presetRun launchPresetRun) error {
	js := generateJS(presetRun.JSConfig)
	if err := os.WriteFile(presetRun.JSFile, []byte(js), 0o600); err != nil {
		return &PresetError{
			Preset: presetRun.Label,
			Field:  "",
			Err:    fmt.Errorf("failed to write script: %w", err),
		}
	}

	return nil
}

func runLaunchPresetScriptAndCommand(
	conn *dbus.Conn,
	presetRun launchPresetRun,
	scriptPath string,
) (*exec.Cmd, error) {
	if err := runScript(conn, presetRun.ScriptName, scriptPath); err != nil {
		return nil, newExitError(exitCodeLoadFailed, err)
	}

	cmdProc, err := launchCommand(presetRun.Command)
	if err != nil {
		return nil, newExitError(
			exitCodeLaunchFailed,
			fmt.Errorf("failed to launch command for preset %s: %w", presetRun.Label, err),
		)
	}

	return cmdProc, nil
}

func launchTemplatePresets(
	conn *dbus.Conn,
	results <-chan placeResult,
	presets []Preset,
	tempDir string, callbackService string,
	timeout time.Duration,
) ([]string, []*exec.Cmd, error) {
	scriptNames := make([]string, 0, len(presets))
	cmdProcs := make([]*exec.Cmd, 0, len(presets))

	for i, preset := range presets {
		presetRun, err := buildLaunchPresetRun(i, preset, tempDir, callbackService)
		if err != nil {
			return scriptNames, cmdProcs, err
		}

		if err := writeLaunchPresetJSFile(presetRun); err != nil {
			return scriptNames, cmdProcs, err
		}

		scriptPath, err := loadLaunchPresetScript(conn, presetRun)
		if err != nil {
			return scriptNames, cmdProcs, err
		}

		scriptNames = append(scriptNames, presetRun.ScriptName)

		cmdProc, err := runLaunchPresetScriptAndCommand(conn, presetRun, scriptPath)
		if err != nil {
			return scriptNames, cmdProcs, err
		}

		cmdProcs = append(cmdProcs, cmdProc)

		if err := waitForLaunchPresetCallback(
			results,
			presetRun.Label,
			presetRun.ScriptName,
			timeout,
		); err != nil {
			return scriptNames, cmdProcs, err
		}
	}

	return scriptNames, cmdProcs, nil
}

func buildLaunchPresetRun(
	index int,
	preset Preset,
	tempDir string,
	callbackService string,
) (launchPresetRun, error) {
	label := presetLabel(index, preset.Name)
	tile := normalizeTileValue(preset.Tile)

	anchor := preset.Anchor
	if anchor == "" {
		anchor = "top-left"
	}

	geom, err := resolveLaunchPresetGeometry(preset, tile)
	if err != nil {
		return launchPresetRun{}, &PresetError{Preset: label, Field: "geometry", Err: err}
	}

	if preset.Centered {
		anchor = "center"
		geom.X = GeomValue{Value: 50, Percent: true}
		geom.Y = GeomValue{Value: 50, Percent: true}
	}

	scriptName := fmt.Sprintf("kwinl-%d-%d-%s", os.Getpid(), index, generateRandomSuffix())
	jsFile := filepath.Join(tempDir, scriptName+".js")
	jsCfg := jsPlacementConfig{
		ScriptName:      scriptName,
		App:             preset.App,
		Match:           preset.Match,
		Anchor:          anchor,
		Monitor:         preset.Monitor,
		Desktop:         preset.Desktop,
		Pinned:          preset.Pinned,
		Minimized:       preset.Minimized,
		KeepAbove:       preset.KeepAbove,
		KeepBelow:       preset.KeepBelow,
		Maximized:       preset.Maximized,
		FullScreen:      preset.FullScreen,
		Tile:            tile,
		Geom:            geom,
		Verbose:         verboseFlag,
		CallbackService: callbackService,
		CallbackToken:   scriptName,
		KeepMode:        false,
	}

	return launchPresetRun{
		Label:      label,
		ScriptName: scriptName,
		JSFile:     jsFile,
		Command:    []string(preset.Command),
		JSConfig:   jsCfg,
	}, nil
}

func presetLabel(index int, name string) string {
	if name != "" {
		return name
	}

	return fmt.Sprintf("#%d", index)
}

func resolveLaunchPresetGeometry(preset Preset, tile string) (ParsedGeometry, error) {
	geomProvided := hasAllPresetGeometry(preset.Geometry)
	if geomProvided || tile == "" {
		return parsePresetGeometry(preset.Geometry, preset.Centered)
	}

	return defaultLaunchPresetGeometry(), nil
}

func defaultLaunchPresetGeometry() ParsedGeometry {
	// Geometry is optional for quick-tiling presets.
	return ParsedGeometry{
		X: GeomValue{Value: 0, Percent: false},
		Y: GeomValue{Value: 0, Percent: false},
		W: GeomValue{Value: 100, Percent: true},
		H: GeomValue{Value: 100, Percent: true},
	}
}

func initLaunchCallback(conn *dbus.Conn, presetCount int) (*placeReceiver, string, error) {
	recv := &placeReceiver{ch: make(chan placeResult, presetCount+2)}
	callbackService := fmt.Sprintf(
		"io.github.kwinl.Place.p%d.r%s",
		os.Getpid(),
		generateRandomSuffix(),
	)

	reply, err := conn.RequestName(callbackService, dbus.NameFlagDoNotQueue)
	if err != nil {
		return nil, "", newExitError(
			exitCodeDBusFailure,
			fmt.Errorf("cannot acquire launch place D-Bus name %q: %w", callbackService, err),
		)
	}

	if reply != dbus.RequestNameReplyPrimaryOwner {
		return nil, "", newExitError(
			exitCodeDBusFailure,
			fmt.Errorf(
				"cannot acquire launch place D-Bus name %q: %w",
				callbackService,
				errAlreadyOwned,
			),
		)
	}

	if err := conn.Export(recv, dbus.ObjectPath(placeObjectPath), placeIface); err != nil {
		return nil, "", newExitError(
			exitCodeDBusFailure,
			fmt.Errorf("cannot export launch place D-Bus object: %w", err),
		)
	}

	return recv, callbackService, nil
}

func loadLaunchPresetScript(conn *dbus.Conn, preset launchPresetRun) (string, error) {
	scriptPath, err := loadScript(conn, preset.JSFile, preset.ScriptName)
	if err == nil {
		return scriptPath, nil
	}

	if warning, ok := errors.AsType[*ScriptPathError](err); ok {
		log.Printf("warning: preset %s: %v", preset.Label, warning)
		return scriptPath, nil
	}

	return "", newExitError(
		exitCodeLoadFailed,
		fmt.Errorf("loadScript failed for preset %s: %w", preset.Label, err),
	)
}

func nextLaunchPresetCallback(
	ch <-chan placeResult,
	callbackToken string,
	timeout time.Duration,
) (placeResult, bool) {
	timer := time.NewTimer(launchPresetWait(timeout))

	defer func() {
		if !timer.Stop() {
			select {
			case <-timer.C:
			default:
			}
		}
	}()

	for {
		select {
		case result := <-ch:
			if result.CallbackToken != callbackToken {
				verbosef(
					"launch preset callback token mismatch: expected=%s got=%s windowID=%s caption=%s geometry=%s",
					callbackToken,
					result.CallbackToken,
					result.WindowID,
					result.Caption,
					result.Geometry,
				)

				continue
			}

			return result, true
		case <-timer.C:
			return placeResult{
				CallbackToken: "",
				Success:       false,
				WindowID:      "",
				Caption:       "",
				Geometry:      "",
				Message:       "",
			}, false
		}
	}
}

func placementCallbackError(result placeResult) error {
	if result.Success {
		return nil
	}

	message := strings.TrimSpace(result.Message)
	if message == "" {
		message = "placement failed"
	}

	return &ValidationError{
		Field:   "target",
		Value:   "",
		Message: message,
	}
}

func placementTimeoutError(timeout time.Duration) error {
	return newExitError(
		exitCodeLoadFailed,
		fmt.Errorf("placement timed out after %s (%w)", timeout, errNoPlacementCallbackReceived),
	)
}

func waitForLaunchPresetCallback(
	ch <-chan placeResult,
	label string,
	callbackToken string,
	timeout time.Duration,
) error {
	result, ok := nextLaunchPresetCallback(ch, callbackToken, timeout)
	if ok {
		verbosef(
			"launch preset %s placement callback: success=%v windowID=%s caption=%s geometry=%s",
			label,
			result.Success,
			result.WindowID,
			result.Caption,
			result.Geometry,
		)

		if err := placementCallbackError(result); err != nil {
			return presetErr(label, err)
		}

		return nil
	}

	perPresetWait := launchPresetWait(timeout)

	verbosef("launch preset %s placement callback timeout after %s; continuing",
		label, perPresetWait)

	return presetErr(label, placementTimeoutError(perPresetWait))
}

func launchPresetWait(timeout time.Duration) time.Duration {
	if timeout > 0 {
		return timeout
	}

	return time.Duration(defaultTimeoutSec) * time.Second
}

func parseLaunchTemplateInput(args []string, stdin io.Reader) (Template, error) {
	if len(args) > 1 {
		return Template{}, &ValidationError{
			Field:   "launch",
			Value:   "",
			Message: "expected at most one layout argument",
		}
	}

	if len(args) == 1 {
		target := strings.TrimSpace(args[0])
		if target == "" {
			return Template{}, &ValidationError{
				Field:   fieldLayout,
				Value:   "",
				Message: "path is required",
			}
		}

		if target == "-" {
			return parseTemplateFromReader("stdin", stdin)
		}

		return parseTemplate(target)
	}

	hasPipedInput, err := stdinHasPipedData(stdin)
	if err != nil {
		return Template{}, fmt.Errorf("failed to inspect stdin: %w", err)
	}

	if !hasPipedInput {
		return Template{}, &ValidationError{
			Field:   fieldLayout,
			Value:   "",
			Message: "expected a layout file path or piped stdin (use '-' to read stdin explicitly)",
		}
	}

	return parseTemplateFromReader("stdin", stdin)
}

func stdinHasPipedData(stdin io.Reader) (bool, error) {
	f, ok := stdin.(*os.File)
	if !ok {
		// Non-file readers are usually intentional (tests or injected input).
		return true, nil
	}

	info, err := f.Stat()
	if err != nil {
		return false, fmt.Errorf("stat stdin: %w", err)
	}

	return (info.Mode() & os.ModeCharDevice) == 0, nil
}

func parseTemplateFromReader(source string, r io.Reader) (Template, error) {
	data, err := io.ReadAll(r)
	if err != nil {
		return Template{}, &TemplateError{Path: source, Reason: "failed to read stdin", Err: err}
	}

	if len(bytes.TrimSpace(data)) == 0 {
		return Template{}, &TemplateError{Path: source, Reason: "empty input", Err: nil}
	}

	jsonTemplate, jsonErr := parseTemplateJSON(source, data)
	if jsonErr == nil {
		return jsonTemplate, nil
	}

	yamlTemplate, yamlErr := parseTemplateYAML(source, data)
	if yamlErr == nil {
		return yamlTemplate, nil
	}

	return Template{}, &TemplateError{
		Path:   source,
		Reason: "invalid YAML/JSON",
		Err:    fmt.Errorf("json parse error: %w; yaml parse error: %w", jsonErr, yamlErr),
	}
}

func parseTemplateJSON(source string, data []byte) (Template, error) {
	var template Template
	if err := json.Unmarshal(data, &template); err != nil {
		return Template{}, &TemplateError{Path: source, Reason: "invalid JSON", Err: err}
	}

	return template, nil
}

func parseTemplateYAML(source string, data []byte) (Template, error) {
	var template Template
	if err := yaml.Unmarshal(data, &template); err != nil {
		return Template{}, &TemplateError{Path: source, Reason: "invalid YAML", Err: err}
	}

	return template, nil
}

//nolint:unparam // D-Bus method signature requires *dbus.Error return; always nil.
func (r *captureReceiver) Send(payload string) (bool, *dbus.Error) {
	select {
	case r.ch <- payload:
	default:
	}

	return true, nil
}

//nolint:unparam // D-Bus method signature requires *dbus.Error return; always nil.
func (r *placeReceiver) Placed(
	callbackToken string,
	success bool,
	windowID string,
	caption string,
	geom string,
	message string,
) (bool, *dbus.Error) {
	select {
	case r.ch <- placeResult{
		CallbackToken: callbackToken,
		Success:       success,
		WindowID:      windowID,
		Caption:       caption,
		Geometry:      geom,
		Message:       message,
	}:
	default:
	}

	return true, nil
}

func runCapture(cmd *cobra.Command, args []string) error {
	outPath, format, err := parseCaptureOutputTarget(args)
	if err != nil {
		return err
	}

	timeout, err := parseTimeout(captureTimeoutFlag)
	if err != nil {
		return err
	}

	tempDir, err := os.MkdirTemp("", "kwinl-capture-*")
	if err != nil {
		return fmt.Errorf("failed to create temp dir: %w", err)
	}

	defer func() {
		if err := os.RemoveAll(tempDir); err != nil {
			log.Printf("warning: failed to remove temp dir %s: %v", tempDir, err)
		}
	}()

	conn, err := dbus.ConnectSessionBus()
	if err != nil {
		return newExitError(
			exitCodeDBusFailure,
			fmt.Errorf("cannot connect to session D-Bus: %w", err),
		)
	}

	defer func() {
		if err := conn.Close(); err != nil {
			log.Printf("warning: failed to close D-Bus connection: %v", err)
		}
	}()

	recv, serviceName, err := initCaptureCallback(conn)
	if err != nil {
		return err
	}

	scriptName, err := startCaptureScript(conn, tempDir, serviceName)
	if err != nil {
		return err
	}
	defer unloadScript(conn, scriptName)

	payload, err := waitForCapturePayload(recv.ch, timeout)
	if err != nil {
		return err
	}

	template, err := buildTemplateFromCapturePayload(payload)
	if err != nil {
		return capturePayloadError(err)
	}

	warnCaptureNonLaunchablePresets(template)

	data, err := marshalCaptureTemplate(template, format)
	if err != nil {
		return err
	}

	return writeCaptureOutput(outPath, data)
}

func capturePayloadError(err error) error {
	var validationErr *ValidationError
	if errors.As(err, &validationErr) && validationErr.Field == "capture" {
		return newExitError(exitCodeNoMatch, err)
	}

	return newExitError(exitCodeLoadFailed, fmt.Errorf("invalid capture payload: %w", err))
}

func initCaptureCallback(conn *dbus.Conn) (*captureReceiver, string, error) {
	recv := &captureReceiver{ch: make(chan string, 1)}
	serviceName := fmt.Sprintf(
		"io.github.kwinl.Capture.p%d.r%s",
		os.Getpid(),
		generateRandomSuffix(),
	)

	reply, err := conn.RequestName(serviceName, dbus.NameFlagDoNotQueue)
	if err != nil {
		return nil, "", newExitError(
			exitCodeDBusFailure,
			fmt.Errorf("cannot acquire capture D-Bus name %q: %w", serviceName, err),
		)
	}

	if reply != dbus.RequestNameReplyPrimaryOwner {
		return nil, "", newExitError(
			exitCodeDBusFailure,
			fmt.Errorf("cannot acquire capture D-Bus name %q: %w", serviceName, errAlreadyOwned),
		)
	}

	if err := conn.Export(recv, dbus.ObjectPath(captureObjectPath), captureIface); err != nil {
		return nil, "", newExitError(
			exitCodeDBusFailure,
			fmt.Errorf("cannot export capture D-Bus object: %w", err),
		)
	}

	return recv, serviceName, nil
}

func startCaptureScript(conn *dbus.Conn, tempDir string, serviceName string) (string, error) {
	scriptName := fmt.Sprintf("kwinl-capture-%d-%s", os.Getpid(), generateRandomSuffix())
	jsFile := filepath.Join(tempDir, scriptName+".js")
	opts := captureOptions{
		InferCommand:   captureInferCommandFlag,
		IncludeUnknown: captureIncludeUnknown,
		CurrentDesktop: captureCurrentDesktop,
		MonitorFilter:  captureMonitorFilter,
	}
	js := generateCaptureJS(scriptName, serviceName, opts)

	if err := os.WriteFile(jsFile, []byte(js), 0o600); err != nil {
		return "", fmt.Errorf("failed to write capture JS file: %w", err)
	}

	scriptPath, err := loadScript(conn, jsFile, scriptName)
	if err != nil {
		if warning, ok := errors.AsType[*ScriptPathError](err); ok {
			log.Printf("warning: %v", warning)
		} else {
			return "", newExitError(exitCodeLoadFailed, fmt.Errorf("loadScript failed: %w", err))
		}
	}

	if err := runScript(conn, scriptName, scriptPath); err != nil {
		return "", newExitError(exitCodeLoadFailed, err)
	}

	return scriptName, nil
}

func waitForCapturePayload(ch <-chan string, timeout time.Duration) (string, error) {
	timer := time.NewTimer(timeout)
	defer timer.Stop()

	select {
	case payload := <-ch:
		return payload, nil
	case <-timer.C:
		return "", newExitError(
			exitCodeLoadFailed,
			fmt.Errorf("capture timed out after %s (%w)", timeout, errNoCapturePayloadReceived),
		)
	}
}

func marshalCaptureTemplate(template Template, format string) ([]byte, error) {
	if format == formatJSON {
		data, err := json.MarshalIndent(template, "", "  ")
		if err != nil {
			return nil, fmt.Errorf("failed to marshal JSON: %w", err)
		}

		return append(data, '\n'), nil
	}

	return marshalTemplateYAML(template)
}

func writeCaptureOutput(outPath string, data []byte) error {
	if outPath == "-" {
		written, err := io.Copy(os.Stdout, bytes.NewReader(data))
		if err != nil {
			return fmt.Errorf("failed to write stdout: %w", err)
		}

		if written != int64(len(data)) {
			return fmt.Errorf("failed to write stdout: %w", io.ErrShortWrite)
		}

		return nil
	}

	return writeCaptureFile(outPath, data)
}

func writeCaptureFile(outPath string, data []byte) (err error) {
	resolved, resolveErr := filepath.EvalSymlinks(outPath)
	if resolveErr == nil {
		outPath = resolved
	} else if !errors.Is(resolveErr, os.ErrNotExist) {
		return fmt.Errorf("resolve capture output: %w", resolveErr)
	}

	dir, err := os.OpenRoot(filepath.Dir(outPath))
	if err != nil {
		return fmt.Errorf("open capture directory: %w", err)
	}
	defer func() { err = errors.Join(err, dir.Close()) }()

	name := filepath.Base(outPath)
	mode := os.FileMode(0o600)

	info, err := dir.Stat(name)
	if err == nil {
		mode = info.Mode().Perm()
	} else if !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("stat capture output: %w", err)
	}

	file, err := os.CreateTemp(dir.Name(), ".capture-*")
	if err != nil {
		return fmt.Errorf("create capture output: %w", err)
	}

	tempName := filepath.Base(file.Name())
	defer func() {
		if removeErr := dir.Remove(
			tempName,
		); removeErr != nil &&
			!errors.Is(removeErr, os.ErrNotExist) {
			err = errors.Join(err, fmt.Errorf("remove temporary capture output: %w", removeErr))
		}
	}()

	if err := file.Chmod(mode); err != nil {
		return fmt.Errorf("set capture output permissions: %w", errors.Join(err, file.Close()))
	}

	if err := writeCaptureData(file, data); err != nil {
		return err
	}

	if err := dir.Rename(tempName, name); err != nil {
		return fmt.Errorf("replace capture output: %w", err)
	}

	return nil
}

func writeCaptureData(file *os.File, data []byte) error {
	if _, err := file.Write(data); err != nil {
		return fmt.Errorf("write capture output: %w", errors.Join(err, file.Close()))
	}

	if err := file.Sync(); err != nil {
		return fmt.Errorf("sync capture output: %w", errors.Join(err, file.Close()))
	}

	if err := file.Close(); err != nil {
		return fmt.Errorf("close capture output: %w", err)
	}

	return nil
}

func parseCaptureOutputTarget(args []string) (string, string, error) {
	outPath := "-"
	if len(args) > 0 {
		outPath = strings.TrimSpace(args[0])
	}

	if outPath == "" {
		outPath = "-"
	}

	format := "yaml"

	if outPath != "-" {
		ext := strings.ToLower(filepath.Ext(outPath))
		switch ext {
		case ".yaml", ".yml":
			format = "yaml"
		case ".json":
			format = formatJSON
		default:
			return "", "", &ValidationError{
				Field:   "output",
				Value:   outPath,
				Message: "expected .yaml/.yml/.json output file (or '-' for stdout)",
			}
		}
	}

	return outPath, format, nil
}

func runValidate(cmd *cobra.Command, args []string) error {
	templatePath := args[0]

	template, err := parseTemplate(templatePath)
	if err != nil {
		return formatValidationFailure(templatePath, err)
	}

	if template.Timeout != "" {
		if _, err := parseTimeout(template.Timeout); err != nil {
			return formatValidationFailure(templatePath, err)
		}
	}

	if err := validateTemplate(template); err != nil {
		return formatValidationFailure(templatePath, err)
	}

	fmt.Printf("✓ %s is valid (%d presets)\n", filepath.Base(templatePath), len(template.Presets))

	return nil
}

func formatValidationFailure(path string, err error) error {
	fmt.Fprintf(os.Stderr, "✗ %s validation failed:\n", filepath.Base(path))
	fmt.Fprintf(os.Stderr, "  %v\n", err)

	return reportedExitError(exitCodeUsage, err)
}

func runCleanup(cmd *cobra.Command, args []string) error {
	verbosef("connecting to session D-Bus")

	conn, err := dbus.ConnectSessionBus()
	if err != nil {
		return newExitError(
			exitCodeDBusFailure,
			fmt.Errorf("cannot connect to session D-Bus: %w", err),
		)
	}

	defer func() {
		if err := conn.Close(); err != nil {
			log.Printf("warning: failed to close D-Bus connection: %v", err)
		}
	}()

	scripts, err := discoverKwinLayoutScripts(conn)

	scripts, err = validateCleanupDiscovery(scripts, err)
	if err != nil {
		return err
	}

	if len(scripts) == 0 {
		fmt.Println("no orphaned kwinl scripts found")
		return nil
	}

	count := 0

	var unloadErrors []error

	for _, script := range scripts {
		if cleanupDryRunFlag {
			fmt.Printf("would unload: %s\n", script.Name)
		} else {
			verbosef("unloading script %s", script.Name)

			if err := unloadTrackedScript(conn, script); err != nil {
				unloadErrors = append(unloadErrors, err)
				fmt.Fprintf(os.Stderr, "failed to unload %s: %v\n", script.Name, err)

				continue
			}

			if err := removeScriptMarker(script); err != nil {
				unloadErrors = append(unloadErrors, err)
				fmt.Fprintf(
					os.Stderr,
					"failed to remove tracking marker for %s: %v\n",
					script.Name,
					err,
				)

				continue
			}

			fmt.Printf("✓ unloaded %s\n", script.Name)
		}

		count++
	}

	if cleanupDryRunFlag {
		fmt.Printf("total: %d script(s)\n", count)
	} else {
		fmt.Printf("✓ unloaded %d script(s)\n", count)
	}

	if len(unloadErrors) > 0 {
		return newExitError(
			exitCodeDBusFailure,
			fmt.Errorf(
				"failed to clean up %d script(s): %w",
				len(unloadErrors),
				errors.Join(unloadErrors...),
			),
		)
	}

	return nil
}

func validateCleanupDiscovery(scripts []trackedScript, err error) ([]trackedScript, error) {
	if err == nil {
		return scripts, nil
	}

	return nil, newExitError(exitCodeDBusFailure, err)
}

func discoverKwinLayoutScripts(conn *dbus.Conn) ([]trackedScript, error) {
	tracked, err := readScriptMarkers()
	if err != nil {
		return nil, fmt.Errorf("read script tracking markers: %w", err)
	}

	legacy, err := discoverLegacyKwinLayoutScripts(conn)
	if err != nil {
		if len(tracked) == 0 {
			return nil, err
		}

		verbosef("legacy script discovery failed; using exact tracking markers: %v", err)

		return tracked, nil
	}

	seen := make(map[string]bool, len(tracked)+len(legacy))

	merged := make([]trackedScript, 0, len(tracked)+len(legacy))
	for _, script := range append(tracked, legacy...) {
		if seen[script.Name] {
			continue
		}

		seen[script.Name] = true
		merged = append(merged, script)
	}

	return merged, nil
}

func discoverLegacyKwinLayoutScripts(conn *dbus.Conn) ([]trackedScript, error) {
	obj := conn.Object(dbusDestination, dbus.ObjectPath(dbusScriptingPath))

	var xmlData string

	err := obj.Call("org.freedesktop.DBus.Introspectable.Introspect", 0).Store(&xmlData)
	if err != nil {
		return nil, fmt.Errorf("introspection failed: %w", err)
	}

	verbosef("introspection result: %d bytes", len(xmlData))

	var scripts []trackedScript

	scriptPathRe := regexp.MustCompile(`<node name="(Script\d+)"`)
	matches := scriptPathRe.FindAllStringSubmatch(xmlData, -1)

	for _, match := range matches {
		if len(match) < 2 {
			continue
		}

		nodeName := match[1]
		scriptPath := fmt.Sprintf("%s/%s", dbusScriptingPath, nodeName)

		verbosef("checking script at %s", scriptPath)
		scriptObj := conn.Object(dbusDestination, dbus.ObjectPath(scriptPath))

		var pluginName dbus.Variant

		err := scriptObj.Call("org.freedesktop.DBus.Properties.Get", 0, dbusScriptIface, "pluginName").
			Store(&pluginName)
		if err != nil {
			verbosef("could not get pluginName for %s: %v", scriptPath, err)
			continue
		}

		name, ok := pluginName.Value().(string)
		if !ok {
			verbosef("pluginName not a string for %s", scriptPath)
			continue
		}

		verbosef("found script: %s", name)

		if strings.HasPrefix(name, "kwinl-") {
			scripts = append(
				scripts,
				trackedScript{Name: name, ObjectPath: scriptPath, ServiceOwner: "", MarkerPath: ""},
			)
		}
	}

	return scripts, nil
}

func scriptMarkerDir() (string, error) {
	if runtimeDir := strings.TrimSpace(
		os.Getenv("XDG_RUNTIME_DIR"),
	); runtimeDir != "" &&
		filepath.IsAbs(runtimeDir) {
		return filepath.Join(runtimeDir, "kwinl", "scripts"), nil
	}

	cacheDir, err := os.UserCacheDir()
	if err != nil {
		return "", fmt.Errorf("determine user cache directory: %w", err)
	}

	return filepath.Join(cacheDir, "kwinl", "runtime", "scripts"), nil
}

func scriptMarkerPath(scriptName string) (string, error) {
	if !strings.HasPrefix(scriptName, "kwinl-") || filepath.Base(scriptName) != scriptName {
		return "", fmt.Errorf("%w %q", errInvalidScriptName, scriptName)
	}

	dir, err := scriptMarkerDir()
	if err != nil {
		return "", err
	}

	return filepath.Join(dir, scriptName+".json"), nil
}

func writeScriptMarker(script trackedScript) error {
	markerPath, err := scriptMarkerPath(script.Name)
	if err != nil {
		return err
	}

	dir := filepath.Dir(markerPath)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("create marker directory %q: %w", dir, err)
	}

	data, err := json.Marshal(script)
	if err != nil {
		return fmt.Errorf("marshal marker: %w", err)
	}

	temp, err := os.CreateTemp(dir, ".marker-*")
	if err != nil {
		return fmt.Errorf("create temporary marker: %w", err)
	}

	tempPath := temp.Name()

	committed := false
	defer func() {
		if !committed {
			_ = os.Remove(tempPath)
		}
	}()

	if err := temp.Chmod(0o600); err != nil {
		_ = temp.Close()

		return fmt.Errorf("set marker permissions: %w", err)
	}

	if _, err := temp.Write(data); err != nil {
		_ = temp.Close()

		return fmt.Errorf("write marker: %w", err)
	}

	if err := temp.Close(); err != nil {
		return fmt.Errorf("close marker: %w", err)
	}

	if err := os.Rename(tempPath, markerPath); err != nil {
		return fmt.Errorf("commit marker %q: %w", markerPath, err)
	}

	committed = true

	return nil
}

func readScriptMarkers() ([]trackedScript, error) {
	dir, err := scriptMarkerDir()
	if err != nil {
		return nil, err
	}

	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}

	if err != nil {
		return nil, fmt.Errorf("read marker directory %q: %w", dir, err)
	}

	scripts := make([]trackedScript, 0, len(entries))
	for _, entry := range entries {
		if !entry.Type().IsRegular() || filepath.Ext(entry.Name()) != ".json" {
			continue
		}

		markerPath := filepath.Join(dir, entry.Name())

		data, readErr := os.ReadFile(markerPath)
		if readErr != nil {
			log.Printf("warning: failed to read script marker %s: %v", markerPath, readErr)
			continue
		}

		var script trackedScript
		if jsonErr := json.Unmarshal(data, &script); jsonErr != nil {
			log.Printf("warning: ignored invalid script marker %s: %v", markerPath, jsonErr)
			continue
		}

		expectedPath, pathErr := scriptMarkerPath(script.Name)
		if pathErr != nil || expectedPath != markerPath {
			log.Printf("warning: ignored mismatched script marker %s", markerPath)
			continue
		}

		script.MarkerPath = markerPath
		scripts = append(scripts, script)
	}

	return scripts, nil
}

func readScriptMarker(scriptName string) trackedScript {
	markerPath, err := scriptMarkerPath(scriptName)
	if err != nil {
		return trackedScript{Name: scriptName, ObjectPath: "", ServiceOwner: "", MarkerPath: ""}
	}

	data, err := os.ReadFile(markerPath)
	if err != nil {
		return trackedScript{Name: scriptName, ObjectPath: "", ServiceOwner: "", MarkerPath: ""}
	}

	var script trackedScript
	if err := json.Unmarshal(data, &script); err != nil || script.Name != scriptName {
		return trackedScript{
			Name:         scriptName,
			ObjectPath:   "",
			ServiceOwner: "",
			MarkerPath:   markerPath,
		}
	}

	script.MarkerPath = markerPath

	return script
}

func removeScriptMarker(script trackedScript) error {
	markerPath := script.MarkerPath
	if markerPath == "" {
		var err error

		markerPath, err = scriptMarkerPath(script.Name)
		if err != nil {
			return err
		}
	}

	if err := os.Remove(markerPath); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("remove marker %q: %w", markerPath, err)
	}

	return nil
}

func unloadTrackedScript(conn *dbus.Conn, script trackedScript) error {
	scriptingObj := conn.Object(dbusDestination, dbus.ObjectPath(dbusScriptingPath))

	unloadCall := scriptingObj.Call(dbusScriptingIface+".unloadScript", 0, script.Name)
	if unloadCall.Err == nil {
		return nil
	}

	if script.ObjectPath == "" {
		return unloadCall.Err
	}

	if script.ServiceOwner == "" {
		return unloadCall.Err
	}

	currentOwner, err := kwinServiceOwner(conn)
	if err != nil {
		return fmt.Errorf("verify KWin service owner before exact stop: %w", err)
	}

	if currentOwner != script.ServiceOwner {
		verbosef(
			"discarding stale marker for %s: KWin owner changed from %s to %s",
			script.Name,
			script.ServiceOwner,
			currentOwner,
		)

		return nil
	}

	scriptObj := conn.Object(dbusDestination, dbus.ObjectPath(script.ObjectPath))

	stopCall := scriptObj.Call(dbusScriptIface+".stop", 0)
	if stopCall.Err == nil {
		return nil
	}

	return fmt.Errorf(
		"unload by name: %w; stop object %s: %w",
		unloadCall.Err,
		script.ObjectPath,
		stopCall.Err,
	)
}

func kwinServiceOwner(conn *dbus.Conn) (string, error) {
	const (
		dbusService   = "org.freedesktop.DBus"
		dbusObject    = "/org/freedesktop/DBus"
		dbusInterface = "org.freedesktop.DBus"
	)

	obj := conn.Object(dbusService, dbus.ObjectPath(dbusObject))

	var owner string
	if err := obj.Call(dbusInterface+".GetNameOwner", 0, dbusDestination).
		Store(&owner); err != nil {
		return "", fmt.Errorf("get owner of %s: %w", dbusDestination, err)
	}

	return owner, nil
}

func marshalTemplateYAML(template Template) ([]byte, error) {
	var node yaml.Node
	if err := node.Encode(template); err != nil {
		return nil, fmt.Errorf("failed to encode YAML: %w", err)
	}

	setCommandFlowStyle(&node)
	normalizeCaptureNumericScalars(&node)

	data, err := yaml.Marshal(&node)
	if err != nil {
		return nil, fmt.Errorf("failed to marshal YAML: %w", err)
	}

	return data, nil
}

func setCommandFlowStyle(node *yaml.Node) {
	switch node.Kind {
	case yaml.DocumentNode:
		setCommandFlowStyleNodes(node.Content)
	case yaml.MappingNode:
		setCommandFlowStyleMapping(node)
	case yaml.SequenceNode:
		setCommandFlowStyleNodes(node.Content)
	case yaml.ScalarNode:
		return
	case yaml.AliasNode:
		if node.Alias != nil {
			setCommandFlowStyle(node.Alias)
		}
	}
}

func normalizeCaptureNumericScalars(node *yaml.Node) {
	switch node.Kind {
	case yaml.DocumentNode:
		normalizeCaptureNumericScalarsNodes(node.Content)
	case yaml.SequenceNode:
		normalizeCaptureNumericScalarsNodes(node.Content)
	case yaml.MappingNode:
		normalizeCaptureNumericScalarsMapping(node)
	case yaml.ScalarNode:
		return
	case yaml.AliasNode:
		if node.Alias != nil {
			normalizeCaptureNumericScalars(node.Alias)
		}
	}
}

func normalizeCaptureNumericScalarsNodes(nodes []*yaml.Node) {
	for _, c := range nodes {
		normalizeCaptureNumericScalars(c)
	}
}

func normalizeCaptureNumericScalarsMapping(node *yaml.Node) {
	for i := 0; i+1 < len(node.Content); i += 2 {
		k := node.Content[i]
		v := node.Content[i+1]
		coerceCaptureNumericScalar(k, v)
		normalizeCaptureNumericScalars(v)
	}
}

func coerceCaptureNumericScalar(key *yaml.Node, value *yaml.Node) {
	if key.Kind != yaml.ScalarNode || value.Kind != yaml.ScalarNode {
		return
	}

	if !isCaptureNumericScalarKey(key.Value) {
		return
	}

	if !isYAMLIntegerLikeString(value.Value) {
		return
	}

	value.Tag = "!!int"
	value.Style = 0
}

func isCaptureNumericScalarKey(v string) bool {
	_, ok := captureNumericScalarKeys[v]
	return ok
}

func isYAMLIntegerLikeString(v string) bool {
	_, err := strconv.Atoi(strings.TrimSpace(v))
	return err == nil
}

func setCommandFlowStyleNodes(nodes []*yaml.Node) {
	for _, c := range nodes {
		setCommandFlowStyle(c)
	}
}

func setCommandFlowStyleMapping(node *yaml.Node) {
	for i := 0; i+1 < len(node.Content); i += 2 {
		k := node.Content[i]

		v := node.Content[i+1]
		if k.Kind == yaml.ScalarNode && k.Value == "command" && v.Kind == yaml.SequenceNode {
			v.Style = yaml.FlowStyle
		}

		setCommandFlowStyle(v)
	}
}

func buildTemplateFromCapturePayload(payload string) (Template, error) {
	var cp capturePayload
	if err := json.Unmarshal([]byte(payload), &cp); err != nil {
		return Template{}, fmt.Errorf("parse capture payload JSON: %w", err)
	}

	var presets []Preset

	for _, p := range cp.Presets {
		app := strings.TrimSpace(p.App)

		match := strings.TrimSpace(p.Match)
		if app == "" && match == "" {
			continue
		}

		pr := Preset{
			Name:       p.Name,
			App:        app,
			Match:      match,
			Command:    nil,
			Anchor:     p.Anchor,
			Monitor:    p.Monitor,
			Desktop:    p.Desktop,
			Tile:       "",
			Maximized:  p.Maximized,
			FullScreen: p.FullScreen,
			Centered:   false,
			Pinned:     p.Pinned,
			Minimized:  false,
			KeepAbove:  false,
			KeepBelow:  false,
			Geometry: PresetGeometry{
				X:      p.Geom.X,
				Y:      p.Geom.Y,
				Width:  p.Geom.Width,
				Height: p.Geom.Height,
			},
		}

		if len(p.Command) > 0 {
			pr.Command = CommandSpec(p.Command)
		} else if captureInferCommandFlag && app != "" {
			pr.Command = CommandSpec([]string{"gtk-launch", app})
		}

		presets = append(presets, pr)
	}

	if len(presets) == 0 {
		return Template{}, &ValidationError{
			Field:   "capture",
			Value:   "",
			Message: "no capturable windows found",
		}
	}

	return Template{Version: layoutVersion, Timeout: "", Presets: presets}, nil
}

func warnCaptureNonLaunchablePresets(template Template) {
	missingCommandLabels := captureMissingCommandPresetLabels(template)
	if len(missingCommandLabels) == 0 {
		return
	}

	fmt.Fprintf(os.Stderr,
		"warning: captured %d preset(s) without command; \"kwinl launch\" will reject them: %s\n",
		len(missingCommandLabels), strings.Join(missingCommandLabels, ", "))
	fmt.Fprintln(os.Stderr,
		"warning: add command manually or recapture with --infer-command and identifiable app IDs")
}

func captureMissingCommandPresetLabels(template Template) []string {
	labels := make([]string, 0, len(template.Presets))
	for i, p := range template.Presets {
		if len(p.Command) == 0 {
			labels = append(labels, presetLabel(i, p.Name))
		}
	}

	return labels
}

func isSupportedLayoutExt(ext string) bool {
	switch strings.ToLower(ext) {
	case ".yaml", ".yml", ".json":
		return true
	default:
		return false
	}
}

func getLayoutsDir() (string, error) {
	configDir, err := os.UserConfigDir()
	if err != nil {
		return "", fmt.Errorf("failed to resolve user config directory: %w", err)
	}

	return filepath.Join(configDir, "kwinl"), nil
}

func ensureLayoutsDir() (string, error) {
	layoutsDir, err := getLayoutsDir()
	if err != nil {
		return "", err
	}

	if err := os.MkdirAll(layoutsDir, 0o755); err != nil {
		return "", fmt.Errorf("failed to create layouts directory %q: %w", layoutsDir, err)
	}

	return layoutsDir, nil
}

func collectLayoutFiles(dir string) ([]layoutFile, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, fmt.Errorf("read layouts directory %q: %w", dir, err)
	}

	layouts := make([]layoutFile, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}

		fileName := entry.Name()

		ext := filepath.Ext(fileName)
		if !isSupportedLayoutExt(ext) {
			continue
		}

		layouts = append(layouts, layoutFile{
			Base: strings.TrimSuffix(fileName, ext),
			File: fileName,
			Path: filepath.Join(dir, fileName),
		})
	}

	slices.SortFunc(layouts, func(a, b layoutFile) int {
		if cmp := strings.Compare(a.Base, b.Base); cmp != 0 {
			return cmp
		}

		return strings.Compare(a.File, b.File)
	})

	return layouts, nil
}

func formatLayoutList(layouts []layoutFile) []string {
	baseCount := make(map[string]int, len(layouts))
	for _, layout := range layouts {
		baseCount[layout.Base]++
	}

	items := make([]string, 0, len(layouts))
	for _, layout := range layouts {
		if baseCount[layout.Base] > 1 {
			items = append(items, fmt.Sprintf("%s (%s)", layout.Base, layout.File))
			continue
		}

		items = append(items, layout.Base)
	}

	return items
}

func resolveLayoutByName(name string) (layoutFile, error) {
	layoutsDir, err := getLayoutsDir()
	if err != nil {
		return layoutFile{}, err
	}

	return resolveLayoutByNameInDir(layoutsDir, name)
}

func resolveLayoutByNameInDir(layoutsDir string, name string) (layoutFile, error) {
	name, err := normalizeLayoutLookupName(name)
	if err != nil {
		return layoutFile{}, err
	}

	layout, handled, err := resolveLayoutByExactFilename(layoutsDir, name)
	if err != nil {
		return layoutFile{}, err
	}

	if handled {
		return layout, nil
	}

	return resolveLayoutByBasename(layoutsDir, name)
}

func normalizeLayoutLookupName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return "", &ValidationError{Field: fieldLayout, Value: "", Message: "name is required"}
	}

	if filepath.Base(name) != name {
		return "", &ValidationError{
			Field:   fieldLayout,
			Value:   name,
			Message: "must be a layout name, not a path",
		}
	}

	return name, nil
}

func resolveLayoutByExactFilename(layoutsDir string, name string) (layoutFile, bool, error) {
	ext := filepath.Ext(name)
	if ext == "" {
		return layoutFile{Base: "", File: "", Path: ""}, false, nil
	}

	if !isSupportedLayoutExt(ext) {
		return layoutFile{}, true, &ValidationError{
			Field:   fieldLayout,
			Value:   name,
			Message: "unsupported extension (expected .yaml, .yml, or .json)",
		}
	}

	path := filepath.Join(layoutsDir, name)

	info, err := os.Stat(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return layoutFile{}, true, layoutNotFoundError(layoutsDir, name)
		}

		return layoutFile{}, true, fmt.Errorf("failed to access layout %q: %w", name, err)
	}

	if info.IsDir() {
		return layoutFile{}, true, &ValidationError{
			Field:   fieldLayout,
			Value:   name,
			Message: "refers to a directory",
		}
	}

	return layoutFile{
		Base: strings.TrimSuffix(name, ext),
		File: name,
		Path: path,
	}, true, nil
}

func resolveLayoutByBasename(layoutsDir string, name string) (layoutFile, error) {
	layouts, err := collectLayoutFiles(layoutsDir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return layoutFile{}, layoutNotFoundError(layoutsDir, name)
		}

		return layoutFile{}, fmt.Errorf("failed to list layouts in %q: %w", layoutsDir, err)
	}

	matches := make([]layoutFile, 0, 2)

	for _, layout := range layouts {
		if layout.Base == name {
			matches = append(matches, layout)
		}
	}

	if len(matches) == 0 {
		return layoutFile{}, layoutNotFoundError(layoutsDir, name)
	}

	if len(matches) == 1 {
		return matches[0], nil
	}

	fileNames := make([]string, 0, len(matches))
	for _, m := range matches {
		fileNames = append(fileNames, m.File)
	}

	return layoutFile{}, &ValidationError{
		Field: fieldLayout,
		Value: name,
		Message: "ambiguous name; matches: " + strings.Join(
			fileNames,
			", ",
		) + " (use an exact filename)",
	}
}

func layoutNotFoundError(layoutsDir string, name string) error {
	return &ValidationError{
		Field:   fieldLayout,
		Value:   name,
		Message: fmt.Sprintf("not found in %q", layoutsDir),
	}
}

func parseTemplate(path string) (Template, error) {
	ext := strings.ToLower(filepath.Ext(path))
	if !isSupportedLayoutExt(ext) {
		return Template{}, &TemplateError{
			Path:   path,
			Reason: "unsupported file extension (expected .yaml, .yml, or .json)",
			Err:    nil,
		}
	}

	data, err := os.ReadFile(path)
	if err != nil {
		return Template{}, &TemplateError{Path: path, Reason: "failed to read file", Err: err}
	}

	if ext == ".json" {
		return parseTemplateJSON(path, data)
	}

	return parseTemplateYAML(path, data)
}

func validateTemplate(t Template) error {
	if len(t.Presets) == 0 {
		return &ValidationError{
			Field:   "presets",
			Value:   "",
			Message: "at least one preset is required",
		}
	}

	for i, p := range t.Presets {
		if err := validatePreset(i, p); err != nil {
			return err
		}
	}

	return nil
}

func validatePreset(index int, p Preset) error {
	label := presetLabel(index, p.Name)

	if err := validatePresetIdentity(label, p); err != nil {
		return err
	}

	tile, err := validatePresetTile(label, p)
	if err != nil {
		return err
	}

	geomComplete, err := validatePresetGeometryRequirements(label, p, tile)
	if err != nil {
		return err
	}

	if err := validatePresetGeometryValues(label, p, geomComplete); err != nil {
		return err
	}

	if err := validatePresetAnchor(label, p); err != nil {
		return err
	}

	if err := validatePresetMaximized(label, p); err != nil {
		return err
	}

	return validatePresetStateConflicts(label, p)
}

func validatePresetIdentity(label string, p Preset) error {
	if strings.TrimSpace(p.App) == "" && strings.TrimSpace(p.Match) == "" {
		return presetErr(
			label,
			&ValidationError{
				Field:   "app/match",
				Value:   "",
				Message: "either app or match is required",
			},
		)
	}

	if strings.TrimSpace(p.Match) != "" {
		if err := validateRegex(p.Match); err != nil {
			return presetErr(
				label,
				&ValidationError{
					Field:   "match",
					Value:   p.Match,
					Message: "invalid regex: " + err.Error(),
				},
			)
		}
	}

	if len(p.Command) == 0 {
		return presetErr(
			label,
			&ValidationError{Field: "command", Value: "", Message: "required field is missing"},
		)
	}

	if strings.TrimSpace(p.Command[0]) == "" {
		return presetErr(
			label,
			&ValidationError{Field: "command", Value: "", Message: "executable must not be empty"},
		)
	}

	return nil
}

func validatePresetTile(label string, p Preset) (string, error) {
	tile := normalizeTileValue(p.Tile)
	if !isValidTile(tile) {
		return "", presetErr(label, &ValidationError{
			Field: "tile",
			Value: p.Tile,
			Message: "valid values: left, right, top, bottom, " +
				"top-left, top-right, bottom-left, bottom-right (or empty)",
		})
	}

	if tile == "" {
		return tile, nil
	}

	if p.Centered {
		return "", presetErr(
			label,
			&ValidationError{Field: "centered", Value: "", Message: "cannot be combined with tile"},
		)
	}

	if p.Maximized != "" {
		return "", presetErr(
			label,
			&ValidationError{
				Field:   "maximized",
				Value:   "",
				Message: "cannot be combined with tile",
			},
		)
	}

	if p.FullScreen {
		return "", presetErr(
			label,
			&ValidationError{
				Field:   "fullscreen",
				Value:   "",
				Message: "cannot be combined with tile",
			},
		)
	}

	return tile, nil
}

func validatePresetGeometryRequirements(label string, p Preset, tile string) (bool, error) {
	geomProvided := hasAnyPresetGeometry(p.Geometry)

	geomComplete := hasRequiredPresetGeometry(p.Geometry, p.Centered)
	if geomProvided && !geomComplete {
		message := "x, y, width, height must all be set together"
		if p.Centered {
			message = "width and height must both be set when centered is true"
		}

		return false, presetErr(label, &ValidationError{
			Field:   "geometry",
			Value:   "",
			Message: message,
		})
	}

	if !geomComplete && tile == "" {
		return false, presetErr(
			label,
			&ValidationError{Field: "geometry", Value: "", Message: "required unless tile is set"},
		)
	}

	return geomComplete, nil
}

func validatePresetGeometryValues(label string, p Preset, geomComplete bool) error {
	if !geomComplete {
		return nil
	}

	geom, err := parsePresetGeometry(p.Geometry, p.Centered)
	if err != nil {
		return &PresetError{Preset: label, Field: "geometry", Err: err}
	}

	if geom.W.Value <= 0 {
		return presetErr(
			label,
			&GeometryError{Component: "width", Value: "", Reason: geometryReasonMustBePositive},
		)
	}

	if geom.H.Value <= 0 {
		return presetErr(
			label,
			&GeometryError{Component: "height", Value: "", Reason: geometryReasonMustBePositive},
		)
	}

	return nil
}

func validatePresetAnchor(label string, p Preset) error {
	if p.Anchor == "" || isValidAnchor(p.Anchor) {
		return nil
	}

	return presetErr(label, &ValidationError{
		Field:   "anchor",
		Value:   p.Anchor,
		Message: "valid anchors: " + strings.Join(validAnchors, ", "),
	})
}

func validatePresetMaximized(label string, p Preset) error {
	if isValidMaximized(p.Maximized) {
		return nil
	}

	return presetErr(label, &ValidationError{
		Field:   "maximized",
		Value:   p.Maximized,
		Message: "valid values: horizontal, vertical, both (or empty)",
	})
}

func validatePresetStateConflicts(label string, p Preset) error {
	if p.KeepAbove && p.KeepBelow {
		return presetErr(label, &ValidationError{
			Field:   "keepAbove/keepBelow",
			Value:   "",
			Message: "keepAbove and keepBelow cannot both be true",
		})
	}

	if p.FullScreen && p.Maximized != "" {
		return presetErr(label, &ValidationError{
			Field:   "fullscreen/maximized",
			Value:   "",
			Message: "fullscreen cannot be combined with maximized",
		})
	}

	return nil
}

func presetErr(label string, err error) error {
	return &PresetError{Preset: label, Field: "", Err: err}
}

func isValidMaximized(v string) bool {
	return slices.Contains(validMaximizedValues, v)
}

func isValidTile(v string) bool {
	return slices.Contains(validTileValues, v)
}

func normalizeTileValue(v string) string {
	return strings.ToLower(strings.TrimSpace(v))
}

func hasAnyPresetGeometry(pg PresetGeometry) bool {
	return strings.TrimSpace(pg.X) != "" ||
		strings.TrimSpace(pg.Y) != "" ||
		strings.TrimSpace(pg.Width) != "" ||
		strings.TrimSpace(pg.Height) != ""
}

func hasAllPresetGeometry(pg PresetGeometry) bool {
	return strings.TrimSpace(pg.X) != "" &&
		strings.TrimSpace(pg.Y) != "" &&
		strings.TrimSpace(pg.Width) != "" &&
		strings.TrimSpace(pg.Height) != ""
}

func hasRequiredPresetGeometry(pg PresetGeometry, centered bool) bool {
	if centered {
		return strings.TrimSpace(pg.Width) != "" &&
			strings.TrimSpace(pg.Height) != ""
	}

	return hasAllPresetGeometry(pg)
}

func determineLaunchTimeout(t Template) (time.Duration, error) {
	if launchTimeoutFlag != "" {
		return parseTimeout(launchTimeoutFlag)
	}

	if t.Timeout != "" {
		return parseTimeout(t.Timeout)
	}

	return time.Duration(defaultTimeoutSec) * time.Second, nil
}

func unloadAllScripts(conn *dbus.Conn, scriptNames []string) {
	for _, name := range scriptNames {
		unloadScript(conn, name)
	}
}

func parseTimeout(s string) (time.Duration, error) {
	if d, err := time.ParseDuration(s); err == nil {
		if d <= 0 {
			return 0, &ValidationError{
				Field:   "timeout",
				Value:   s,
				Message: "must be greater than 0",
			}
		}

		return d, nil
	}

	if secs, err := strconv.ParseInt(s, 10, 64); err == nil {
		if secs <= 0 {
			return 0, &ValidationError{
				Field:   "timeout",
				Value:   s,
				Message: "must be greater than 0",
			}
		}

		if secs > math.MaxInt64/int64(time.Second) {
			return 0, &ValidationError{Field: "timeout", Value: s, Message: "duration is too large"}
		}

		return time.Duration(secs) * time.Second, nil
	}

	return 0, &ValidationError{
		Field:   "timeout",
		Value:   s,
		Message: "expected duration (e.g., 8s, 500ms) or integer seconds",
	}
}

func generateScriptName() string {
	return fmt.Sprintf("kwinl-%d-%s", os.Getpid(), generateRandomSuffix())
}

func generateRandomSuffix() string {
	randomBytes := make([]byte, 6)
	if _, err := rand.Read(randomBytes); err == nil {
		return hex.EncodeToString(randomBytes)
	}

	log.Printf("warning: crypto/rand.Read failed; falling back to time-based suffix")

	now := max(time.Now().UnixNano(), 0)
	pid := os.Getpid()
	// #nosec G115 -- now is clamped to non-negative above.
	return fmt.Sprintf("%x%x", uint64(now), uint32(pid))
}

func parseGeomValue(s string, component string, allowEmpty bool) (GeomValue, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		if allowEmpty {
			return GeomValue{Value: 0, Percent: false}, nil
		}

		return GeomValue{}, &GeometryError{
			Component: component,
			Value:     "",
			Reason:    "required",
		}
	}

	if before, ok := strings.CutSuffix(s, "%"); ok {
		pct, err := strconv.Atoi(before)
		if err != nil {
			return GeomValue{}, &GeometryError{
				Component: component,
				Value:     s,
				Reason:    "invalid percentage format",
			}
		}

		if pct < 0 || pct > 100 {
			return GeomValue{}, &GeometryError{
				Component: component,
				Value:     s,
				Reason:    "percentage must be 0-100",
			}
		}

		return GeomValue{Value: pct, Percent: true}, nil
	}

	val, err := strconv.Atoi(s)
	if err != nil {
		return GeomValue{}, &GeometryError{
			Component: component,
			Value:     s,
			Reason:    "must be an integer or percentage",
		}
	}

	return GeomValue{Value: val, Percent: false}, nil
}

func parseGeom(s string) (ParsedGeometry, error) {
	parts := strings.Split(s, ",")
	if len(parts) != 4 {
		return ParsedGeometry{}, &ValidationError{
			Field:   "geom",
			Value:   s,
			Message: "expected x,y,w,h (4 comma-separated values)",
		}
	}

	return parseGeomParts(parts, false)
}

func parsePointGeometry(s string, field string) (pointGeometry, error) {
	parts := strings.Split(s, ",")
	if len(parts) != 2 {
		return pointGeometry{}, &ValidationError{
			Field:   field,
			Value:   s,
			Message: "expected x,y (2 comma-separated values)",
		}
	}

	x, err := parseGeomValue(parts[0], "x", false)
	if err != nil {
		return pointGeometry{}, err
	}

	y, err := parseGeomValue(parts[1], "y", false)
	if err != nil {
		return pointGeometry{}, err
	}

	return pointGeometry{X: x, Y: y}, nil
}

func parseSizeGeometry(s string, field string) (sizeGeometry, error) {
	parts := strings.Split(s, ",")
	if len(parts) != 2 {
		return sizeGeometry{}, &ValidationError{
			Field:   field,
			Value:   s,
			Message: "expected width,height (2 comma-separated values)",
		}
	}

	w, err := parseGeomValue(parts[0], "width", false)
	if err != nil {
		return sizeGeometry{}, err
	}

	h, err := parseGeomValue(parts[1], "height", false)
	if err != nil {
		return sizeGeometry{}, err
	}

	if w.Value <= 0 {
		return sizeGeometry{}, &GeometryError{
			Component: "width",
			Value:     "",
			Reason:    geometryReasonMustBePositive,
		}
	}

	if h.Value <= 0 {
		return sizeGeometry{}, &GeometryError{
			Component: "height",
			Value:     "",
			Reason:    geometryReasonMustBePositive,
		}
	}

	return sizeGeometry{W: w, H: h}, nil
}

func parsePlaceGeom(s string, centered bool) (ParsedGeometry, error) {
	if !centered {
		return parseGeom(s)
	}

	parts := strings.Split(s, ",")
	if len(parts) == 2 {
		parts = []string{"", "", parts[0], parts[1]}
	}

	if len(parts) != 4 {
		message := "expected x,y,w,h (4 comma-separated values)"
		if centered {
			message = "expected w,h (2 comma-separated values) or x,y,w,h (4 comma-separated values)"
		}

		return ParsedGeometry{}, &ValidationError{
			Field:   "geom",
			Value:   s,
			Message: message,
		}
	}

	return parseGeomParts(parts, centered)
}

func parseGeomParts(parts []string, allowEmptyXY bool) (ParsedGeometry, error) {
	x, err := parseGeomValue(parts[0], "x", allowEmptyXY)
	if err != nil {
		return ParsedGeometry{}, err
	}

	y, err := parseGeomValue(parts[1], "y", allowEmptyXY)
	if err != nil {
		return ParsedGeometry{}, err
	}

	w, err := parseGeomValue(parts[2], "width", false)
	if err != nil {
		return ParsedGeometry{}, err
	}

	h, err := parseGeomValue(parts[3], "height", false)
	if err != nil {
		return ParsedGeometry{}, err
	}

	if w.Value <= 0 {
		return ParsedGeometry{}, &GeometryError{
			Component: "width",
			Value:     "",
			Reason:    geometryReasonMustBePositive,
		}
	}

	if h.Value <= 0 {
		return ParsedGeometry{}, &GeometryError{
			Component: "height",
			Value:     "",
			Reason:    geometryReasonMustBePositive,
		}
	}

	return ParsedGeometry{X: x, Y: y, W: w, H: h}, nil
}

func parsePresetGeometry(pg PresetGeometry, centered bool) (ParsedGeometry, error) {
	x, err := parseGeomValue(pg.X, "x", centered)
	if err != nil {
		return ParsedGeometry{}, err
	}

	y, err := parseGeomValue(pg.Y, "y", centered)
	if err != nil {
		return ParsedGeometry{}, err
	}

	w, err := parseGeomValue(pg.Width, "width", false)
	if err != nil {
		return ParsedGeometry{}, err
	}

	h, err := parseGeomValue(pg.Height, "height", false)
	if err != nil {
		return ParsedGeometry{}, err
	}

	if w.Value <= 0 {
		return ParsedGeometry{}, &GeometryError{
			Component: "width",
			Value:     "",
			Reason:    geometryReasonMustBePositive,
		}
	}

	if h.Value <= 0 {
		return ParsedGeometry{}, &GeometryError{
			Component: "height",
			Value:     "",
			Reason:    geometryReasonMustBePositive,
		}
	}

	return ParsedGeometry{X: x, Y: y, W: w, H: h}, nil
}

func writeJSFile(cfg Config, callbackService string, keepMode bool) error {
	jsCfg := jsPlacementConfig{
		ScriptName:      cfg.ScriptName,
		App:             cfg.App,
		Match:           cfg.Match,
		Anchor:          cfg.Anchor,
		Monitor:         cfg.Monitor,
		Desktop:         cfg.Desktop,
		Tile:            "",
		Pinned:          cfg.Pinned,
		Minimized:       cfg.Minimized,
		KeepAbove:       cfg.KeepAbove,
		KeepBelow:       cfg.KeepBelow,
		Maximized:       "",
		FullScreen:      false,
		Geom:            cfg.Geom,
		Verbose:         verboseFlag,
		CallbackService: callbackService,
		CallbackToken:   cfg.ScriptName,
		KeepMode:        keepMode,
	}
	js := generateJS(jsCfg)

	if err := os.WriteFile(cfg.JSFile, []byte(js), 0o600); err != nil {
		return fmt.Errorf("write placement JS file %q: %w", cfg.JSFile, err)
	}

	return nil
}

func (p *splitCommandParser) flush() {
	if !p.inArg && p.buf.Len() == 0 {
		return
	}

	p.args = append(p.args, p.buf.String())
	p.buf.Reset()
	p.inArg = false
}

func (p *splitCommandParser) consumeEscaped(r rune) bool {
	if !p.escaped {
		return false
	}

	p.buf.WriteRune(r)
	p.escaped = false

	return true
}

func (p *splitCommandParser) startEscape(r rune) bool {
	if r != '\\' || p.inSingle {
		return false
	}

	p.escaped = true

	return true
}

func (p *splitCommandParser) toggleQuote(r rune) bool {
	switch {
	case r == '\'' && !p.inDouble:
		p.inSingle = !p.inSingle
		p.inArg = true

		return true
	case r == '"' && !p.inSingle:
		p.inDouble = !p.inDouble
		p.inArg = true

		return true
	default:
		return false
	}
}

func isSplitCommandWhitespace(r rune) bool {
	return r == ' ' || r == '\t' || r == '\n'
}

func (p *splitCommandParser) consume(r rune) {
	if p.consumeEscaped(r) {
		return
	}

	if p.startEscape(r) {
		return
	}

	if p.toggleQuote(r) {
		return
	}

	if isSplitCommandWhitespace(r) && !p.inSingle && !p.inDouble {
		p.flush()
		return
	}

	p.inArg = true
	p.buf.WriteRune(r)
}

func splitCommand(input string) ([]string, error) {
	var parser splitCommandParser

	for _, r := range input {
		parser.consume(r)
	}

	if parser.escaped {
		return nil, errSplitCommandUnfinishedEscape
	}

	if parser.inSingle || parser.inDouble {
		return nil, errSplitCommandUnterminatedQuote
	}

	parser.flush()

	return parser.args, nil
}

func mustJSONString(v string) string {
	return mustJSON(v)
}

func mustJSON(v any) string {
	data, err := json.Marshal(v)
	if err != nil {
		panic(fmt.Sprintf("marshal JSON: %v", err))
	}

	return string(data)
}

func geomValueJS(v GeomValue) string {
	return fmt.Sprintf("{ value: %d, percent: %v }", v.Value, v.Percent)
}

func windowSelectorVarsJS(selector windowSelector) string {
	return fmt.Sprintf(`var TARGET_ID = %s;
var TARGET_APP = %s;
var TARGET_MATCH = %s;
var TARGET_CLASS = %s;
var TARGET_DESKTOP = %s;
var TARGET_MONITOR = %s;
var TARGET_STATES = %s;
var TARGET_ANY = %v;
var TARGET_LIMIT = %d;`,
		mustJSONString(selector.ID),
		mustJSONString(selector.App),
		mustJSONString(selector.Match),
		mustJSONString(selector.Class),
		mustJSONString(selector.Desktop),
		mustJSONString(selector.Monitor),
		mustJSON(selector.States),
		selector.Any,
		selector.Limit,
	)
}

func windowMatchingJS() string {
	return `
function idOf(w) { return "" + w.internalId; }

function windowStringProp(w, name) {
  try {
    var v = w[name];
    if (v === undefined || v === null) return "";
    return "" + v;
  } catch (e) {
    return "";
  }
}

function windowIds(w) {
  var ids = [];
  function add(v) {
    if (v === undefined || v === null) return;
    var s = ("" + v).trim();
    if (s === "") return;
    for (var i = 0; i < ids.length; i++) {
      if (ids[i] === s) return;
    }
    ids.push(s);
  }

  add(windowStringProp(w, "desktopFileName"));
  add(windowStringProp(w, "resourceClass"));
  add(windowStringProp(w, "resourceName"));
  add(windowStringProp(w, "appId"));
  return ids;
}

function appTargetMatches(id, target) {
  if (!id || !target) return false;
  if (id === target) return true;
  if (id === (target + ".desktop")) return true;
  if (id.endsWith("/" + target + ".desktop")) return true;
  if (id.endsWith("/" + target)) return true;

  var idLower = id.toLowerCase();
  var targetLower = target.toLowerCase();
  if (idLower === targetLower) return true;
  if (idLower === (targetLower + ".desktop")) return true;
  if (idLower.endsWith("/" + targetLower + ".desktop")) return true;
  if (idLower.endsWith("/" + targetLower)) return true;

  function stripPathAndDesktop(s) {
    var out = s;
    var slash = out.lastIndexOf("/");
    if (slash >= 0) out = out.slice(slash + 1);
    if (out.endsWith(".desktop")) out = out.slice(0, -8);
    return out;
  }

  function lastSegment(s) {
    var dot = s.lastIndexOf(".");
    if (dot >= 0 && dot + 1 < s.length) return s.slice(dot + 1);
    return s;
  }

  function stripInstanceSuffix(s) {
    return s.replace(/-[0-9]+$/, "");
  }

  var idNorm = stripPathAndDesktop(idLower);
  var targetNorm = stripPathAndDesktop(targetLower);
  if (idNorm === targetNorm) return true;
  if (targetNorm.indexOf(".") >= 0) return stripInstanceSuffix(idNorm) === stripInstanceSuffix(targetNorm);

  var idTail = stripInstanceSuffix(lastSegment(idNorm));
  var targetTail = stripInstanceSuffix(lastSegment(targetNorm));
  if (idTail !== "" && idTail === targetTail) return true;

  if (idNorm.startsWith(targetNorm + "-")) return true;
  if (targetNorm.startsWith(idNorm + "-")) return true;
  return false;
}

function isManageable(w) {
  if (!w) return false;
  if (w.deleted) return false;
  if (w.specialWindow) return false;
  if (w.popupWindow) return false;
  if (w.dock) return false;
  if (w.desktopWindow) return false;
  return true;
}

function regexMatches(value, pattern) {
  if (pattern === "") return true;
  try {
    return new RegExp(pattern, "u").test(value || "");
  } catch (e) {
    vlog("regexMatches: regex error", e);
    return false;
  }
}

function appMatchesTarget(w) {
  if (TARGET_APP === "") return true;
  var ids = windowIds(w);
  for (var i = 0; i < ids.length; i++) {
    if (appTargetMatches(ids[i], TARGET_APP)) return true;
  }
  return false;
}

function classMatchesTarget(w) {
  if (TARGET_CLASS === "") return true;
  return regexMatches(windowStringProp(w, "resourceClass"), TARGET_CLASS) ||
    regexMatches(windowStringProp(w, "resourceName"), TARGET_CLASS);
}

function outputName(out) {
  if (!out) return "";
  try { if (out.name) return "" + out.name; } catch (e) {}
  try { if (out.connector) return "" + out.connector; } catch (e) {}
  try { if (out.connectorName) return "" + out.connectorName; } catch (e) {}
  return "";
}

function normalizedName(s) {
  return ("" + s).toLowerCase().replace(/[^a-z0-9]/g, "");
}

function outputIndex(out) {
  var screens = workspace.screens || [];
  for (var i = 0; i < screens.length; i++) {
    if (screens[i] === out) return i;
  }
  return -1;
}

function findOutputForWindow(w) {
  var fg = w.frameGeometry;
  var cx = Math.round(fg.x + fg.width / 2);
  var cy = Math.round(fg.y + fg.height / 2);
  var screens = workspace.screens || [];
  for (var i = 0; i < screens.length; i++) {
    var g = screens[i].geometry;
    if (cx >= g.x && cx < g.x + g.width && cy >= g.y && cy < g.y + g.height) {
      return screens[i];
    }
  }
  return null;
}

function monitorMatchesTarget(w) {
  if (TARGET_MONITOR === "") return true;
  var out = findOutputForWindow(w);
  if (!out) return false;
  var target = ("" + TARGET_MONITOR).trim();
  if (/^\d+$/.test(target)) {
    return outputIndex(out) === parseInt(target, 10);
  }
  var screens = workspace.screens || [];
  for (var i = 0; i < screens.length; i++) {
    if (outputName(screens[i]).toLowerCase() === target.toLowerCase()) return out === screens[i];
  }
  var have = normalizedName(outputName(out));
  var want = normalizedName(target);
  return want !== "" && have !== "" && (have === want || have.endsWith(want) || want.endsWith(have));
}

function findDesktopTarget(target) {
  if (target === "") return null;
  if (target === "current") return workspace.currentDesktop;
  var desktops = workspace.desktops || [];
  if (/^\d+$/.test(target)) {
    var idx = parseInt(target, 10);
    if (!isNaN(idx) && idx >= 1 && idx <= desktops.length) return desktops[idx - 1];
  }
  for (var i = 0; i < desktops.length; i++) {
    var d = desktops[i];
    if (!d) continue;
    try { if (d.name === target) return d; } catch (e) {}
    try { if (d.id === target) return d; } catch (e) {}
  }
  return null;
}

function desktopNameForWindow(w) {
  try {
    if (w.desktops && w.desktops.length > 0) {
      var d = w.desktops[0];
      if (d && d.name) return "" + d.name;
    }
  } catch (e) {}
  return "";
}

function desktopIndexForDesktop(desk) {
  var desktops = workspace.desktops || [];
  for (var i = 0; i < desktops.length; i++) {
    if (desktops[i] === desk) return i + 1;
  }
  return 0;
}

function desktopIndexForWindow(w) {
  try {
    if (w.desktops && w.desktops.length > 0) {
      return desktopIndexForDesktop(w.desktops[0]);
    }
  } catch (e) {}
  return 0;
}

function desktopMatchesTarget(w) {
  if (TARGET_DESKTOP === "") return true;
  var target = findDesktopTarget(TARGET_DESKTOP);
  if (!target) return false;
  if (w.onAllDesktops) return true;
  var desks = [];
  try { desks = w.desktops || []; } catch (e) {}
  if (desks.length === 0) return true;
  for (var i = 0; i < desks.length; i++) {
    if (desks[i] === target) return true;
  }
  return false;
}

function windowHasState(w, state) {
  switch (state) {
    case "minimized":
      return !!w.minimized;
    case "fullscreen":
      return !!w.fullScreen;
    case "keep-above":
      return !!w.keepAbove;
    case "keep-below":
      return !!w.keepBelow;
    case "all-desktops":
      return !!w.onAllDesktops || !w.desktops || w.desktops.length === 0;
    default:
      return false;
  }
}

function statesMatchTarget(w) {
  if (TARGET_STATES.length === 0) return true;
  var matched = 0;
  for (var i = 0; i < TARGET_STATES.length; i++) {
    if (windowHasState(w, TARGET_STATES[i])) matched++;
  }
  if (TARGET_ANY) return matched > 0;
  return matched === TARGET_STATES.length;
}

function addSelectorCheck(checks, active, value) {
  if (active) checks.push(!!value);
}

function selectorChecksMatch(checks) {
  if (checks.length === 0) return true;
  if (TARGET_ANY) {
    for (var i = 0; i < checks.length; i++) {
      if (checks[i]) return true;
    }
    return false;
  }
  for (var j = 0; j < checks.length; j++) {
    if (!checks[j]) return false;
  }
  return true;
}

function windowMatches(w) {
  if (!isManageable(w)) return false;

  var checks = [];
  addSelectorCheck(checks, TARGET_ID !== "", idOf(w) === TARGET_ID);
  addSelectorCheck(checks, TARGET_APP !== "", appMatchesTarget(w));
  addSelectorCheck(checks, TARGET_MATCH !== "", regexMatches(w.caption || "", TARGET_MATCH));
  addSelectorCheck(checks, TARGET_CLASS !== "", classMatchesTarget(w));
  addSelectorCheck(checks, TARGET_DESKTOP !== "", desktopMatchesTarget(w));
  addSelectorCheck(checks, TARGET_MONITOR !== "", monitorMatchesTarget(w));
  addSelectorCheck(checks, TARGET_STATES.length > 0, statesMatchTarget(w));
  return selectorChecksMatch(checks);
}

function geometryString(w) {
  try {
    var g = w.frameGeometry;
    return g.x + "," + g.y + "," + g.width + "," + g.height;
  } catch (e) {
    return "";
  }
}

function windowInfo(w) {
  var ids = windowIds(w);
  return {
    id: idOf(w),
    app: ids.length > 0 ? ids[0] : "",
    appIds: ids,
    caption: "" + (w.caption || ""),
    resourceClass: windowStringProp(w, "resourceClass"),
    resourceName: windowStringProp(w, "resourceName"),
    geometry: geometryString(w),
    monitor: outputName(findOutputForWindow(w)),
    desktop: desktopNameForWindow(w),
    desktopIndex: desktopIndexForWindow(w),
    minimized: !!w.minimized,
    keepAbove: !!w.keepAbove,
    keepBelow: !!w.keepBelow,
    fullscreen: !!w.fullScreen,
    onAllDesktops: !!w.onAllDesktops
  };
}
`
}

func generateWindowSearchJS(cfg jsWindowSearchConfig) string {
	scriptNameJSON := mustJSONString(cfg.ScriptName)
	serviceJSON := mustJSONString(cfg.Service)
	pathJSON := mustJSONString(captureObjectPath)
	ifaceJSON := mustJSONString(captureIface)

	return fmt.Sprintf(`// Auto-generated window search script: %s
var SCRIPT_NAME = %s;
%s
var VERBOSE = %v;
var CAP_SERVICE = %s;
var CAP_PATH = %s;
var CAP_IFACE = %s;

function vlog() {
  if (!VERBOSE) return;
  var msg = "[kwinl] ";
  for (var i = 0; i < arguments.length; i++) msg += arguments[i] + " ";
  print(msg);
}

%s

function search() {
  var wins = workspace.stackingOrder || [];
  var found = [];
  for (var i = wins.length - 1; i >= 0; i--) {
    var w = wins[i];
    if (!windowMatches(w)) continue;
    found.push(windowInfo(w));
    if (TARGET_LIMIT > 0 && found.length >= TARGET_LIMIT) break;
  }

  var payload = JSON.stringify({ windows: found });
  try {
    callDBus(CAP_SERVICE, CAP_PATH, CAP_IFACE, "Send", payload);
  } catch (e) { vlog("search: callback error", e); }
  try {
    callDBus("org.kde.KWin", "/Scripting", "org.kde.kwin.Scripting", "unloadScript", SCRIPT_NAME);
  } catch (e) {}
}

search();
`, cfg.ScriptName, scriptNameJSON, windowSelectorVarsJS(cfg.Selector),
		cfg.Verbose, serviceJSON, pathJSON, ifaceJSON, windowMatchingJS())
}

func generateWindowActionJS(cfg jsWindowActionConfig) string {
	scriptNameJSON := mustJSONString(cfg.ScriptName)
	actionJSON := mustJSONString(cfg.Action)
	callbackServiceJSON := mustJSONString(cfg.CallbackService)
	callbackTokenJSON := mustJSONString(cfg.CallbackToken)

	return fmt.Sprintf(
		`// Auto-generated window action script: %s
var SCRIPT_NAME = %s;
%s
var ACTION = %s;
var APPLY_ALL = %v;
var VERBOSE = %v;
var CALLBACK_SERVICE = %s;
var CALLBACK_TOKEN = %s;
var CALLBACK_PATH = "/io/github/kwinl/Place";
var CALLBACK_IFACE = "io.github.kwinl.Place";

function vlog() {
  if (!VERBOSE) return;
  var msg = "[kwinl] ";
  for (var i = 0; i < arguments.length; i++) msg += arguments[i] + " ";
  print(msg);
}

%s

function notify(success, w, message) {
  if (!CALLBACK_SERVICE) return;
  var windowID = "";
  var caption = "";
  var geom = "";
  if (w) {
    try { windowID = "" + w.internalId; } catch (e) {}
    try { caption = "" + (w.caption || ""); } catch (e) {}
    geom = geometryString(w);
  }

  try {
    callDBus(CALLBACK_SERVICE, CALLBACK_PATH, CALLBACK_IFACE, "Placed",
             CALLBACK_TOKEN, success, windowID, caption, geom, "" + message);
    vlog("notify: sent callback success=", success, "message=", message);
  } catch (e) { vlog("notify: error", e); }
}

function finish() {
  try {
    callDBus("org.kde.KWin", "/Scripting", "org.kde.kwin.Scripting", "unloadScript", SCRIPT_NAME);
  } catch (e) { vlog("finish: unload error", e); }
}

function activateWindow(w) {
  try { if (w.minimized) w.minimized = false; } catch (e) {}
  workspace.activeWindow = w;
}

function raiseWindow(w) {
  try { if (w.minimized) w.minimized = false; } catch (e) {}
  try { workspace.activeWindow = w; } catch (e) {}
  if (typeof workspace.raiseWindow === "function") {
    workspace.raiseWindow(w);
    return;
  }
  if (typeof workspace.slotWindowRaise === "function") {
    workspace.slotWindowRaise();
  }
}

function lowerWindow(w) {
  try { workspace.activeWindow = w; } catch (e) {}
  if (typeof workspace.slotWindowLower === "function") {
    workspace.slotWindowLower();
    return;
  }
  w.keepBelow = true;
}

function closeWindow(w) {
  if (typeof w.closeWindow === "function") {
    w.closeWindow();
    return;
  }
  workspace.activeWindow = w;
  workspace.slotWindowClose();
}

function applyAction(w) {
  switch (ACTION) {
    case "activate":
      activateWindow(w);
      return;
    case "raise":
      raiseWindow(w);
      return;
    case "lower":
      lowerWindow(w);
      return;
    case "minimize":
      w.minimized = true;
      return;
    case "unminimize":
      w.minimized = false;
      return;
    case "toggle-minimize":
      w.minimized = !w.minimized;
      return;
    case "keep-above":
      w.keepBelow = false;
      w.keepAbove = true;
      return;
    case "keep-below":
      w.keepAbove = false;
      w.keepBelow = true;
      return;
    case "unset-keep-above":
      w.keepAbove = false;
      return;
    case "unset-keep-below":
      w.keepBelow = false;
      return;
    case "toggle-keep-above":
      w.keepBelow = false;
      w.keepAbove = !w.keepAbove;
      return;
    case "toggle-keep-below":
      w.keepAbove = false;
      w.keepBelow = !w.keepBelow;
      return;
    case "clear-stacking":
      w.keepAbove = false;
      w.keepBelow = false;
      return;
    case "close":
      closeWindow(w);
      return;
    default:
      throw "unknown action: " + ACTION;
  }
}

function runAction() {
  var wins = workspace.stackingOrder || [];
  var first = null;
  var applied = 0;

  for (var i = wins.length - 1; i >= 0; i--) {
    var w = wins[i];
    if (!windowMatches(w)) continue;
    if (!first) first = w;

    try {
      applyAction(w);
      applied++;
    } catch (e) {
      notify(false, w, "failed to apply " + ACTION + ": " + e);
      finish();
      return;
    }

    if (!APPLY_ALL) break;
    if (TARGET_LIMIT > 0 && applied >= TARGET_LIMIT) break;
  }

  if (applied === 0) {
    notify(false, null, "no matching window found");
    finish();
    return;
  }

  notify(true, first, "applied " + ACTION + " to " + applied + " window(s)");
  finish();
}

runAction();
`,
		cfg.ScriptName,
		scriptNameJSON,
		windowSelectorVarsJS(cfg.Selector),
		actionJSON,
		cfg.All,
		cfg.Verbose,
		callbackServiceJSON,
		callbackTokenJSON,
		windowMatchingJS(),
	)
}

func generateWindowGeometryJS(cfg jsWindowGeometryConfig) string {
	scriptNameJSON := mustJSONString(cfg.ScriptName)
	modeJSON := mustJSONString(string(cfg.Mode))
	callbackServiceJSON := mustJSONString(cfg.CallbackService)
	callbackTokenJSON := mustJSONString(cfg.CallbackToken)
	x := cfg.Geom.X
	y := cfg.Geom.Y
	w := cfg.Geom.W

	h := cfg.Geom.H
	switch cfg.Mode {
	case windowGeometryModeMove:
		x = cfg.Point.X
		y = cfg.Point.Y
	case windowGeometryModeResize:
		w = cfg.Size.W
		h = cfg.Size.H
	case windowGeometryModeSet:
	}

	return fmt.Sprintf(`// Auto-generated window geometry script: %s
var SCRIPT_NAME = %s;
%s
var GEOMETRY_MODE = %s;
var APPLY_ALL = %v;
var VERBOSE = %v;
var CALLBACK_SERVICE = %s;
var CALLBACK_TOKEN = %s;
var CALLBACK_PATH = "/io/github/kwinl/Place";
var CALLBACK_IFACE = "io.github.kwinl.Place";
var GEOM_X = %s;
var GEOM_Y = %s;
var GEOM_W = %s;
var GEOM_H = %s;

function vlog() {
  if (!VERBOSE) return;
  var msg = "[kwinl] ";
  for (var i = 0; i < arguments.length; i++) msg += arguments[i] + " ";
  print(msg);
}

%s

function notify(success, w, message) {
  if (!CALLBACK_SERVICE) return;
  var windowID = "";
  var caption = "";
  var geom = "";
  if (w) {
    try { windowID = "" + w.internalId; } catch (e) {}
    try { caption = "" + (w.caption || ""); } catch (e) {}
    geom = geometryString(w);
  }

  try {
    callDBus(CALLBACK_SERVICE, CALLBACK_PATH, CALLBACK_IFACE, "Placed",
             CALLBACK_TOKEN, success, windowID, caption, geom, "" + message);
  } catch (e) { vlog("notify: error", e); }
}

function finish() {
  try {
    callDBus("org.kde.KWin", "/Scripting", "org.kde.kwin.Scripting", "unloadScript", SCRIPT_NAME);
  } catch (e) { vlog("finish: unload error", e); }
}

function monitorGeometryForWindow(w) {
  var out = findOutputForWindow(w);
  if (!out) {
    try { out = workspace.activeScreen; } catch (e) {}
  }
  try {
    if (out && out.geometry) return out.geometry;
  } catch (e) {}
  try {
    if (workspace.virtualScreenGeometry) return workspace.virtualScreenGeometry;
  } catch (e) {}
  return {x: 0, y: 0, width: 1, height: 1};
}

function resolveValue(v, total) {
  return v.percent ? Math.round(total * v.value / 100) : v.value;
}

function applyGeometry(w) {
  var current = w.frameGeometry;
  var base = monitorGeometryForWindow(w);
  var next = {x: current.x, y: current.y, width: current.width, height: current.height};

  switch (GEOMETRY_MODE) {
    case "move":
      next.x = base.x + resolveValue(GEOM_X, base.width);
      next.y = base.y + resolveValue(GEOM_Y, base.height);
      break;
    case "resize":
      next.width = resolveValue(GEOM_W, base.width);
      next.height = resolveValue(GEOM_H, base.height);
      break;
    case "set-geometry":
      next.x = base.x + resolveValue(GEOM_X, base.width);
      next.y = base.y + resolveValue(GEOM_Y, base.height);
      next.width = resolveValue(GEOM_W, base.width);
      next.height = resolveValue(GEOM_H, base.height);
      break;
    default:
      throw "unknown geometry mode: " + GEOMETRY_MODE;
  }

  w.frameGeometry = next;
}

function runGeometry() {
  var wins = workspace.stackingOrder || [];
  var first = null;
  var applied = 0;

  for (var i = wins.length - 1; i >= 0; i--) {
    var w = wins[i];
    if (!windowMatches(w)) continue;
    if (!first) first = w;

    try {
      applyGeometry(w);
      applied++;
    } catch (e) {
      notify(false, w, "failed to apply " + GEOMETRY_MODE + ": " + e);
      finish();
      return;
    }

    if (!APPLY_ALL) break;
    if (TARGET_LIMIT > 0 && applied >= TARGET_LIMIT) break;
  }

  if (applied === 0) {
    notify(false, null, "no matching window found");
    finish();
    return;
  }

  notify(true, first, "applied " + GEOMETRY_MODE + " to " + applied + " window(s)");
  finish();
}

runGeometry();
`, cfg.ScriptName, scriptNameJSON, windowSelectorVarsJS(cfg.Selector),
		modeJSON, cfg.All, cfg.Verbose, callbackServiceJSON, callbackTokenJSON,
		geomValueJS(x), geomValueJS(y),
		geomValueJS(w), geomValueJS(h),
		windowMatchingJS())
}

func generateDesktopQueryJS(
	scriptName string,
	serviceName string,
	mode string,
	verbose bool,
) string {
	return fmt.Sprintf(
		`// Auto-generated desktop query script: %s
var SCRIPT_NAME = %s;
var MODE = %s;
var VERBOSE = %v;
var CAP_SERVICE = %s;
var CAP_PATH = %s;
var CAP_IFACE = %s;

function vlog() {
  if (!VERBOSE) return;
  var msg = "[kwinl] ";
  for (var i = 0; i < arguments.length; i++) msg += arguments[i] + " ";
  print(msg);
}

function desktopInfo(d, idx, current) {
  var id = "";
  var name = "";
  var x11 = 0;
  try { if (d && d.id) id = "" + d.id; } catch (e) {}
  try { if (d && d.name) name = "" + d.name; } catch (e) {}
  try { if (d && d.x11DesktopNumber) x11 = Number(d.x11DesktopNumber); } catch (e) {}
  return {id: id, name: name, index: idx + 1, x11DesktopNumber: x11, current: current};
}

function buildPayload() {
  var desktops = workspace.desktops || [];
  var current = workspace.currentDesktop;
  var infos = [];
  var currentInfo = null;
  for (var i = 0; i < desktops.length; i++) {
    var info = desktopInfo(desktops[i], i, desktops[i] === current);
    infos.push(info);
    if (info.current) currentInfo = info;
  }

  switch (MODE) {
    case "list":
      return {desktops: infos};
    case "current":
      return {current: currentInfo};
    case "count":
      return {count: desktops.length};
    default:
      return {count: desktops.length};
  }
}

function sendPayload() {
  try {
    callDBus(CAP_SERVICE, CAP_PATH, CAP_IFACE, "Send", JSON.stringify(buildPayload()));
  } catch (e) { vlog("sendPayload: callback error", e); }
  try {
    callDBus("org.kde.KWin", "/Scripting", "org.kde.kwin.Scripting", "unloadScript", SCRIPT_NAME);
  } catch (e) {}
}

sendPayload();
`,
		scriptName,
		mustJSONString(scriptName),
		mustJSONString(mode),
		verbose,
		mustJSONString(
			serviceName,
		),
		mustJSONString(captureObjectPath),
		mustJSONString(captureIface),
	)
}

func generateDesktopSetJS(
	scriptName string,
	callbackService string,
	target string,
	verbose bool,
) string {
	return fmt.Sprintf(`// Auto-generated desktop set script: %s
var SCRIPT_NAME = %s;
var TARGET_DESKTOP = %s;
var VERBOSE = %v;
var CALLBACK_SERVICE = %s;
var CALLBACK_PATH = "/io/github/kwinl/Place";
var CALLBACK_IFACE = "io.github.kwinl.Place";

function vlog() {
  if (!VERBOSE) return;
  var msg = "[kwinl] ";
  for (var i = 0; i < arguments.length; i++) msg += arguments[i] + " ";
  print(msg);
}

function notify(success, message) {
  try {
    callDBus(CALLBACK_SERVICE, CALLBACK_PATH, CALLBACK_IFACE, "Placed",
             SCRIPT_NAME, success, "", "", "", "" + message);
  } catch (e) { vlog("notify: error", e); }
}

function finish() {
  try {
    callDBus("org.kde.KWin", "/Scripting", "org.kde.kwin.Scripting", "unloadScript", SCRIPT_NAME);
  } catch (e) {}
}

function findDesktop(target) {
  if (target === "current") return workspace.currentDesktop;
  var desktops = workspace.desktops || [];
  if (/^\d+$/.test(target)) {
    var idx = parseInt(target, 10);
    if (!isNaN(idx) && idx >= 1 && idx <= desktops.length) return desktops[idx - 1];
  }
  for (var i = 0; i < desktops.length; i++) {
    var d = desktops[i];
    try { if (d.name === target) return d; } catch (e) {}
    try { if (d.id === target) return d; } catch (e) {}
  }
  return null;
}

function setDesktop() {
  var desktop = findDesktop(TARGET_DESKTOP);
  if (!desktop) {
    notify(false, "invalid desktop target: " + TARGET_DESKTOP);
    finish();
    return;
  }
  workspace.currentDesktop = desktop;
  notify(true, "set current desktop");
  finish();
}

setDesktop();
`, scriptName, mustJSONString(scriptName), mustJSONString(target), verbose, mustJSONString(callbackService))
}

func generateMouseLocationJS(scriptName string, serviceName string, verbose bool) string {
	return fmt.Sprintf(
		`// Auto-generated mouse location script: %s
var SCRIPT_NAME = %s;
var VERBOSE = %v;
var CAP_SERVICE = %s;
var CAP_PATH = %s;
var CAP_IFACE = %s;

function vlog() {
  if (!VERBOSE) return;
  var msg = "[kwinl] ";
  for (var i = 0; i < arguments.length; i++) msg += arguments[i] + " ";
  print(msg);
}

function outputName(out) {
  if (!out) return "";
  try { if (out.name) return "" + out.name; } catch (e) {}
  try { if (out.connector) return "" + out.connector; } catch (e) {}
  try { if (out.connectorName) return "" + out.connectorName; } catch (e) {}
  return "";
}

function sendPayload() {
  var pos = workspace.cursorPos;
  var out = null;
  try {
    if (typeof workspace.screenAt === "function") out = workspace.screenAt(pos);
  } catch (e) {}
  var payload = {x: Math.round(pos.x), y: Math.round(pos.y), monitor: outputName(out)};
  try {
    callDBus(CAP_SERVICE, CAP_PATH, CAP_IFACE, "Send", JSON.stringify(payload));
  } catch (e) { vlog("sendPayload: callback error", e); }
  try {
    callDBus("org.kde.KWin", "/Scripting", "org.kde.kwin.Scripting", "unloadScript", SCRIPT_NAME);
  } catch (e) {}
}

sendPayload();
`,
		scriptName,
		mustJSONString(scriptName),
		verbose,
		mustJSONString(
			serviceName,
		),
		mustJSONString(captureObjectPath),
		mustJSONString(captureIface),
	)
}

func generateMouseHoveredWindowJS(
	scriptName string,
	serviceName string,
	all bool,
	verbose bool,
) string {
	return fmt.Sprintf(
		`// Auto-generated mouse hovered-window script: %s
var SCRIPT_NAME = %s;
var VERBOSE = %v;
var HOVER_ALL = %v;
var CAP_SERVICE = %s;
var CAP_PATH = %s;
var CAP_IFACE = %s;
var TARGET_ID = "";
var TARGET_APP = "";
var TARGET_MATCH = "";
var TARGET_CLASS = "";
var TARGET_DESKTOP = "";
var TARGET_MONITOR = "";
var TARGET_STATES = [];
var TARGET_ANY = false;
var TARGET_LIMIT = 0;

function vlog() {
  if (!VERBOSE) return;
  var msg = "[kwinl] ";
  for (var i = 0; i < arguments.length; i++) msg += arguments[i] + " ";
  print(msg);
}

%s

function sendPayload() {
  var pos = workspace.cursorPos;
  var count = HOVER_ALL ? -1 : 1;
  var wins = [];
  try {
    wins = workspace.windowAt(pos, count) || [];
  } catch (e) { vlog("windowAt: error", e); }
  var found = [];
  for (var i = 0; i < wins.length; i++) {
    if (isManageable(wins[i])) found.push(windowInfo(wins[i]));
  }
  try {
    callDBus(CAP_SERVICE, CAP_PATH, CAP_IFACE, "Send", JSON.stringify({windows: found}));
  } catch (e) { vlog("sendPayload: callback error", e); }
  try {
    callDBus("org.kde.KWin", "/Scripting", "org.kde.kwin.Scripting", "unloadScript", SCRIPT_NAME);
  } catch (e) {}
}

sendPayload();
`,
		scriptName,
		mustJSONString(scriptName),
		verbose,
		all,
		mustJSONString(
			serviceName,
		),
		mustJSONString(captureObjectPath),
		mustJSONString(captureIface),
		windowMatchingJS(),
	)
}

func generateJS(cfg jsPlacementConfig) string {
	scriptNameJSON := mustJSONString(cfg.ScriptName)
	appJSON := mustJSONString(cfg.App)
	matchJSON := mustJSONString(cfg.Match)
	anchorJSON := mustJSONString(cfg.Anchor)
	monitorJSON := mustJSONString(cfg.Monitor)
	desktopJSON := mustJSONString(cfg.Desktop)
	tileJSON := mustJSONString(cfg.Tile)
	maximizedJSON := mustJSONString(cfg.Maximized)
	callbackServiceJSON := mustJSONString(cfg.CallbackService)
	callbackTokenJSON := mustJSONString(cfg.CallbackToken)

	return fmt.Sprintf(`// Auto-generated: %s
var SCRIPT_NAME = %s;
var TARGET_APP = %s;
var TARGET_MATCH = %s;
var ANCHOR = %s;
var MONITOR = %s;
var DESKTOP = %s;
var TILE = %s;
var PINNED = %v;
var MINIMIZED = %v;
var KEEP_ABOVE = %v;
var KEEP_BELOW = %v;
var MAXIMIZED = %s;
var FULLSCREEN = %v;
var GEOM_X = {value: %d, percent: %v};
var GEOM_Y = {value: %d, percent: %v};
var GEOM_W = {value: %d, percent: %v};
var GEOM_H = {value: %d, percent: %v};
var VERBOSE = %v;
var CALLBACK_SERVICE = %s;
var CALLBACK_TOKEN = %s;
var CALLBACK_PATH = "/io/github/kwinl/Place";
var CALLBACK_IFACE = "io.github.kwinl.Place";
var KEEP_MODE = %v;

function vlog() {
  if (!VERBOSE) return;
  var msg = "[kwinl] ";
  for (var i = 0; i < arguments.length; i++) msg += arguments[i] + " ";
  print(msg);
}

function idOf(w) { return "" + w.internalId; }

function windowIds(w) {
  var ids = [];
  function add(v) {
    if (v === undefined || v === null) return;
    var s = ("" + v).trim();
    if (s === "") return;
    for (var i = 0; i < ids.length; i++) {
      if (ids[i] === s) return;
    }
    ids.push(s);
  }

  try { add(w.desktopFileName); } catch (e) {}
  try { add(w.resourceClass); } catch (e) {}
  try { add(w.resourceName); } catch (e) {}
  try { add(w.appId); } catch (e) {}
  return ids;
}

function appTargetMatches(id, target) {
  if (!id || !target) return false;
  if (id === target) return true;
  if (id === (target + ".desktop")) return true;
  if (id.endsWith("/" + target + ".desktop")) return true;
  if (id.endsWith("/" + target)) return true;

  var idLower = id.toLowerCase();
  var targetLower = target.toLowerCase();
  if (idLower === targetLower) return true;
  if (idLower === (targetLower + ".desktop")) return true;
  if (idLower.endsWith("/" + targetLower + ".desktop")) return true;
  if (idLower.endsWith("/" + targetLower)) return true;

  function stripPathAndDesktop(s) {
    var out = s;
    var slash = out.lastIndexOf("/");
    if (slash >= 0) out = out.slice(slash + 1);
    if (out.endsWith(".desktop")) out = out.slice(0, -8);
    return out;
  }

  function lastSegment(s) {
    var dot = s.lastIndexOf(".");
    if (dot >= 0 && dot + 1 < s.length) return s.slice(dot + 1);
    return s;
  }

  function stripInstanceSuffix(s) {
    // Treat ghostty-like class suffixes (e.g. "-1") as the same base app.
    return s.replace(/-[0-9]+$/, "");
  }

  var idNorm = stripPathAndDesktop(idLower);
  var targetNorm = stripPathAndDesktop(targetLower);
  if (idNorm === targetNorm) return true;
  if (targetNorm.indexOf(".") >= 0) return stripInstanceSuffix(idNorm) === stripInstanceSuffix(targetNorm);

  var idTail = stripInstanceSuffix(lastSegment(idNorm));
  var targetTail = stripInstanceSuffix(lastSegment(targetNorm));
  if (idTail !== "" && idTail === targetTail) return true;

  if (idNorm.startsWith(targetNorm + "-")) return true;
  if (targetNorm.startsWith(idNorm + "-")) return true;
  return false;
}

function appMatches(w) {
  if (TARGET_APP === "" && TARGET_MATCH === "") return false;
  var ids = windowIds(w);
  if (TARGET_APP !== "") {
    for (var i = 0; i < ids.length; i++) {
      if (appTargetMatches(ids[i], TARGET_APP)) {
        vlog("appMatches: id match id=", ids[i], "target=", TARGET_APP);
        return true;
      }
    }
  }
  if (TARGET_MATCH !== "") {
    try {
      var re = new RegExp(TARGET_MATCH, "u");
      var caption = w.caption || "";
      if (re.test(caption)) { vlog("appMatches: regex match caption=", caption); return true; }
    } catch (e) { vlog("appMatches: regex error", e); }
  }
  vlog("appMatches: no match ids=", ids.join("|"), "caption=", w.caption || "");
  return false;
}

function isManageable(w) {
  if (!w) { vlog("isManageable: null window"); return false; }
  if (w.deleted) { vlog("isManageable: deleted"); return false; }
  if (w.specialWindow) { vlog("isManageable: specialWindow"); return false; }
  if (w.popupWindow) { vlog("isManageable: popupWindow"); return false; }
  if (w.dock) { vlog("isManageable: dock"); return false; }
  if (w.desktopWindow) { vlog("isManageable: desktopWindow"); return false; }
  return true;
}

function findMonitor(id) {
  if (!id || id === "") return workspace.activeScreen;
  var screens = workspace.screens || [];
  var idStr = ("" + id).trim();

  function monitorName(mon) {
    try { if (mon.name) return "" + mon.name; } catch (e) {}
    try { if (mon.connector) return "" + mon.connector; } catch (e) {}
    try { if (mon.connectorName) return "" + mon.connectorName; } catch (e) {}
    return "";
  }

  function norm(s) {
    return ("" + s).toLowerCase().replace(/[^a-z0-9]/g, "");
  }

  if (/^\d+$/.test(idStr)) {
    var idx = parseInt(idStr, 10);
    if (!isNaN(idx) && idx >= 0 && idx < screens.length) {
      return screens[idx];
    }
    return null;
  }

  var names = [];
  for (var i = 0; i < screens.length; i++) {
    var nm = monitorName(screens[i]);
    if (nm !== "") names.push(nm);
    if (nm.toLowerCase() === idStr.toLowerCase()) return screens[i];
  }

  var wanted = norm(idStr);
  for (var j = 0; j < screens.length; j++) {
    var n = monitorName(screens[j]);
    if (n === "") continue;
    var m = norm(n);
    if (wanted !== "" && m !== "" && (m === wanted || m.endsWith(wanted) || wanted.endsWith(m))) {
      return screens[j];
    }
  }

  if (names.length > 0) {
    vlog("findMonitor: no match for", idStr, "available=", names.join(","));
  }
  return null;
}

function findDesktop(id) {
  if (!id || id === "") return null;
  var desktops = workspace.desktops;
  if (/^\d+$/.test(id)) {
    var idx = parseInt(id, 10);
    if (idx >= 1 && idx <= desktops.length) return desktops[idx - 1];
  }
  for (var i = 0; i < desktops.length; i++) {
    if (desktops[i].name === id) return desktops[i];
  }
  return null;
}

function windowOnMonitor(w, mon) {
  if (!w || !mon) return false;
  var g = w.frameGeometry;
  var mg = mon.geometry;
  var cx = g.x + g.width / 2;
  var cy = g.y + g.height / 2;
  return cx >= mg.x && cx < (mg.x + mg.width) && cy >= mg.y && cy < (mg.y + mg.height);
}

function resolveGeom(mon) {
  var mg = mon.geometry;
  var w = GEOM_W.percent ? Math.round(mg.width * GEOM_W.value / 100) : GEOM_W.value;
  var h = GEOM_H.percent ? Math.round(mg.height * GEOM_H.value / 100) : GEOM_H.value;
  var x = GEOM_X.percent ? Math.round(mg.width * GEOM_X.value / 100) : GEOM_X.value;
  var y = GEOM_Y.percent ? Math.round(mg.height * GEOM_Y.value / 100) : GEOM_Y.value;

  x += mg.x;
  y += mg.y;

  switch (ANCHOR) {
    case "top-center":
      x -= Math.round(w / 2);
      break;
    case "top-right":
      x -= w;
      break;
    case "center-left":
      y -= Math.round(h / 2);
      break;
    case "center":
      x -= Math.round(w / 2);
      y -= Math.round(h / 2);
      break;
    case "center-right":
      x -= w;
      y -= Math.round(h / 2);
      break;
    case "bottom-left":
      y -= h;
      break;
    case "bottom-center":
      x -= Math.round(w / 2);
      y -= h;
      break;
    case "bottom-right":
      x -= w;
      y -= h;
      break;
  }

  return {x: x, y: y, width: w, height: h};
}

function notifySuccess(w) {
  if (!CALLBACK_SERVICE) return;
  try {
    var g = w.frameGeometry;
    callDBus(CALLBACK_SERVICE, CALLBACK_PATH, CALLBACK_IFACE, "Placed",
             CALLBACK_TOKEN, true, "" + w.internalId, "" + w.caption,
             g.x + "," + g.y + "," + g.width + "," + g.height, "");
    vlog("notifySuccess: sent callback");
  } catch (e) { vlog("notifySuccess: error", e); }
}

function notifyFailure(reason) {
  if (!CALLBACK_SERVICE) return;
  try {
    callDBus(CALLBACK_SERVICE, CALLBACK_PATH, CALLBACK_IFACE, "Placed",
             CALLBACK_TOKEN, false, "", "", "", "" + reason);
    vlog("notifyFailure: sent callback reason=", reason);
  } catch (e) { vlog("notifyFailure: error", e); }
}

function abortPlacement(reason) {
  notifyFailure(reason);
  try {
    callDBus("org.kde.KWin", "/Scripting", "org.kde.kwin.Scripting", "unloadScript", SCRIPT_NAME);
  } catch (e) { vlog("abortPlacement: unload error", e); }
}

var baseline = {};
for (var i = 0; i < workspace.stackingOrder.length; i++) {
  var w0 = workspace.stackingOrder[i];
  if (isManageable(w0) && appMatches(w0)) {
    baseline[idOf(w0)] = true;
    vlog("baseline: excluding pre-existing window id=", idOf(w0), "caption=", w0.caption);
  }
}

var handled = false;
var targetMon = findMonitor(MONITOR);
var targetDesk = PINNED ? null : findDesktop(DESKTOP);
var targetResolutionError = "";
if (MONITOR !== "" && !targetMon) {
  targetResolutionError = "invalid monitor target: " + MONITOR;
} else if (!PINNED && DESKTOP !== "" && !targetDesk) {
  targetResolutionError = "invalid desktop target: " + DESKTOP;
}

var target = null;
if (targetResolutionError === "") {
  target = resolveGeom(targetMon);
  vlog("target geometry:", target.x, target.y, target.width, target.height);
} else {
  vlog("target resolution failed:", targetResolutionError);
  abortPlacement(targetResolutionError);
}

function resolveTileFallbackGeom(mon, tile) {
  var mg = mon.geometry;
  var halfW = Math.round(mg.width / 2);
  var halfH = Math.round(mg.height / 2);
  var leftX = mg.x;
  var rightX = mg.x + mg.width - halfW;
  var topY = mg.y;
  var bottomY = mg.y + mg.height - halfH;

  switch (tile) {
    case "left":
      return {x: leftX, y: topY, width: halfW, height: mg.height};
    case "right":
      return {x: rightX, y: topY, width: halfW, height: mg.height};
    case "top":
      return {x: leftX, y: topY, width: mg.width, height: halfH};
    case "bottom":
      return {x: leftX, y: bottomY, width: mg.width, height: halfH};
    case "top-left":
      return {x: leftX, y: topY, width: halfW, height: halfH};
    case "top-right":
      return {x: rightX, y: topY, width: halfW, height: halfH};
    case "bottom-left":
      return {x: leftX, y: bottomY, width: halfW, height: halfH};
    case "bottom-right":
      return {x: rightX, y: bottomY, width: halfW, height: halfH};
    default:
      return target;
  }
}

function quickTileModeFor(tile) {
  switch (tile) {
    case "left": return 1;
    case "right": return 2;
    case "top": return 4;
    case "bottom": return 8;
    case "top-left": return 5;
    case "top-right": return 6;
    case "bottom-left": return 9;
    case "bottom-right": return 10;
    default: return 0;
  }
}

var targetTileMode = quickTileModeFor(TILE);
if (targetTileMode !== 0) {
  vlog("target tile mode:", TILE, targetTileMode);
  target = resolveTileFallbackGeom(targetMon, TILE);
  vlog("tile fallback geometry:", target.x, target.y, target.width, target.height);
}

function tileShortcutSequence(tile) {
  switch (tile) {
    case "left":
      return ["Window Quick Tile Left"];
    case "right":
      return ["Window Quick Tile Right"];
    case "top":
      return ["Window Quick Tile Top"];
    case "bottom":
      return ["Window Quick Tile Bottom"];
    case "top-left":
      return ["Window Quick Tile Left", "Window Quick Tile Top"];
    case "top-right":
      return ["Window Quick Tile Right", "Window Quick Tile Top"];
    case "bottom-left":
      return ["Window Quick Tile Left", "Window Quick Tile Bottom"];
    case "bottom-right":
      return ["Window Quick Tile Right", "Window Quick Tile Bottom"];
    default:
      return [];
  }
}

function invokeQuickTileShortcut(w, tile) {
  var seq = tileShortcutSequence(tile);
  if (seq.length === 0) return false;

  var want = idOf(w);
  try {
    workspace.activeWindow = w;
  } catch (e) { vlog("invokeQuickTileShortcut: failed to activate window", e); }

  var active = "";
  try {
    if (workspace.activeWindow) active = idOf(workspace.activeWindow);
  } catch (e) {}
  if (active !== want) {
    vlog("invokeQuickTileShortcut: target window is not active (want=", want, "active=", active, "), skipping");
    return false;
  }

  try {
    for (var i = 0; i < seq.length; i++) {
      callDBus("org.kde.kglobalaccel", "/component/kwin",
               "org.kde.kglobalaccel.Component", "invokeShortcut", seq[i]);
      vlog("invokeQuickTileShortcut: invoked", seq[i]);
    }
    return true;
  } catch (e) {
    vlog("invokeQuickTileShortcut: DBus invoke failed", e);
    return false;
  }
}

function tileLooksApplied(w, mon, tile) {
  if (!w || !mon) return false;
  if (!windowOnMonitor(w, mon)) return false;
  var g = w.frameGeometry;
  var mg = mon.geometry;
  var cx = g.x + g.width / 2;
  var cy = g.y + g.height / 2;
  var midX = mg.x + mg.width / 2;
  var midY = mg.y + mg.height / 2;

  switch (tile) {
    case "left":
      return cx < midX;
    case "right":
      return cx > midX;
    case "top":
      return cy < midY;
    case "bottom":
      return cy > midY;
    case "top-left":
      return cx < midX && cy < midY;
    case "top-right":
      return cx > midX && cy < midY;
    case "bottom-left":
      return cx < midX && cy > midY;
    case "bottom-right":
      return cx > midX && cy > midY;
    default:
      return false;
  }
}

function finish() {
  if (KEEP_MODE) {
    vlog("finish: keep mode active, not unloading");
    return;
  }
  vlog("finish: unloading script");
  try { workspace.windowAdded.disconnect(onAdded); } catch (e) {}
  try {
    if (typeof callDBus === "function") {
      callDBus("org.kde.KWin", "/Scripting", "org.kde.kwin.Scripting", "unloadScript", SCRIPT_NAME);
    }
  } catch (e) {}
}

function applyAndStick(w) {
  if (targetResolutionError !== "") return;
  if (handled && !KEEP_MODE) return;
  handled = true;

  vlog("applyAndStick: window caption=", w.caption, "app=", w.desktopFileName, "id=", idOf(w));

  if (MONITOR !== "") {
    try { workspace.sendWindowToOutput(w, targetMon); } catch (e) {}
  }

  if (FULLSCREEN) {
    w.fullScreen = true;
    vlog("applyAndStick: set fullscreen");
    notifySuccess(w);
  } else if (targetTileMode !== 0) {
    if (MONITOR !== "" && !windowOnMonitor(w, targetMon)) {
      vlog("applyAndStick: window not yet on target monitor; tiling with fallback enabled");
    }
    var tileApplied = false;
    try {
      w.quickTileMode = targetTileMode;
      tileApplied = tileLooksApplied(w, targetMon, TILE);
      vlog("applyAndStick: set quickTileMode to", targetTileMode, "applied=", tileApplied);
    } catch (e) {
      vlog("applyAndStick: set quickTileMode failed", e);
    }

    if (!tileApplied) {
      _ = invokeQuickTileShortcut(w, TILE);
      tileApplied = tileLooksApplied(w, targetMon, TILE);
    }

    if (!tileApplied) {
      w.frameGeometry = target;
      vlog("applyAndStick: immediate fallback geometry to", target.x, target.y, target.width, target.height);
    }
  } else {
    w.frameGeometry = target;
    vlog("applyAndStick: set geometry to", target.x, target.y, target.width, target.height);
    if (MAXIMIZED === "both") {
      try { w.setMaximize(true, true); } catch (e) {}
    } else if (MAXIMIZED === "horizontal") {
      try { w.setMaximize(false, true); } catch (e) {}
    } else if (MAXIMIZED === "vertical") {
      try { w.setMaximize(true, false); } catch (e) {}
    }
  }

  if (PINNED) {
    try { w.desktops = []; } catch (e) {}
  } else {
    if (targetDesk) {
      try { w.desktops = [targetDesk]; } catch (e) {}
    }
  }

  if (MINIMIZED) {
    try { w.minimized = true; } catch (e) {}
  }
  if (KEEP_ABOVE) {
    try { w.keepAbove = true; } catch (e) {}
  }
  if (KEEP_BELOW) {
    try { w.keepBelow = true; } catch (e) {}
  }

  var triesLeft = 200;
  var retryLimitLogged = false;
  var notified = false;
  var tileShortcutAttempts = 0;

  function ensure() {
    if (!KEEP_MODE) {
      if (triesLeft > 0) {
        triesLeft--;
      } else if (!retryLimitLogged) {
        // Keep script loaded until launcher cleanup; some apps can re-center very late.
        vlog("ensure: retry budget exhausted; continuing without auto-unload");
        retryLimitLogged = true;
      }
    }

    if (FULLSCREEN) return;

    if (targetTileMode !== 0) {
      if (MONITOR !== "" && !windowOnMonitor(w, targetMon)) {
        vlog("ensure(tile): window not on target monitor, retrying move and continuing");
        try { workspace.sendWindowToOutput(w, targetMon); } catch (e) {}
      }

      var tileOk = tileLooksApplied(w, targetMon, TILE);
      var currentTileMode = 0;
      try { currentTileMode = (w.quickTileMode || 0); } catch (e) {}
      vlog("ensure(tile): current=", currentTileMode, "target=", targetTileMode, "ok=", tileOk, "triesLeft=", triesLeft);

      if (tileOk) {
        if (!notified) {
          notified = true;
          notifySuccess(w);
        }
        return;
      }

      if (tileShortcutAttempts < 6) {
        if (invokeQuickTileShortcut(w, TILE)) {
          vlog("ensure(tile): shortcut invoke attempt", tileShortcutAttempts + 1, "sent");
        }
        tileShortcutAttempts++;
      }

      try { w.quickTileMode = targetTileMode; } catch (e) {}
      w.frameGeometry = target;
      return;
    }

    if (MONITOR !== "" && !windowOnMonitor(w, targetMon)) {
      vlog("ensure: window not on target monitor, retrying move");
      try { workspace.sendWindowToOutput(w, targetMon); } catch (e) {}
    }

    var g = w.frameGeometry;
    var ok =
      (Math.round(g.x) === target.x) &&
      (Math.round(g.y) === target.y) &&
      (Math.round(g.width) === target.width) &&
      (Math.round(g.height) === target.height);

    vlog("ensure: current=", g.x, g.y, g.width, g.height, "target=", target.x, target.y, target.width, target.height, "ok=", ok, "triesLeft=", triesLeft);

    if (ok) {
      if (!notified) {
        notified = true;
        notifySuccess(w);
      }
      // Some apps (notably terminals) can apply a late resize after map.
      // Keep listening for a bit instead of unloading immediately.
      return;
    }

    w.frameGeometry = target;
  }

  try { w.frameGeometryChanged.connect(ensure); } catch (e) {}
  try { w.windowShown.connect(ensure); } catch (e) {}
  try { w.activeChanged.connect(ensure); } catch (e) {}

  ensure();
}

function isNewMatch(w) {
  if (!isManageable(w)) return false;
  if (!appMatches(w)) return false;

  var id = idOf(w);
  if (baseline[id]) {
    vlog("isNewMatch: window in baseline, skipping id=", id);
    return false;
  }
  return true;
}

function onAdded(w) {
  vlog("onAdded: window added caption=", w.caption || "", "id=", idOf(w));
  if ((!handled || KEEP_MODE) && isNewMatch(w)) applyAndStick(w);
}

workspace.windowAdded.connect(onAdded);

for (var i = 0; i < workspace.stackingOrder.length; i++) {
  var w1 = workspace.stackingOrder[i];
  if (!handled && isNewMatch(w1)) {
    vlog("initial scan: found matching window");
    applyAndStick(w1);
    break;
  }
}
	`, cfg.ScriptName, scriptNameJSON, appJSON, matchJSON,
		anchorJSON, monitorJSON, desktopJSON, tileJSON, cfg.Pinned,
		cfg.Minimized, cfg.KeepAbove, cfg.KeepBelow,
		maximizedJSON, cfg.FullScreen,
		cfg.Geom.X.Value, cfg.Geom.X.Percent,
		cfg.Geom.Y.Value, cfg.Geom.Y.Percent,
		cfg.Geom.W.Value, cfg.Geom.W.Percent,
		cfg.Geom.H.Value, cfg.Geom.H.Percent,
		cfg.Verbose, callbackServiceJSON, callbackTokenJSON, cfg.KeepMode)
}

func generateCaptureJS(scriptName string, serviceName string, opts captureOptions) string {
	scriptNameJSON := mustJSONString(scriptName)
	serviceJSON := mustJSONString(serviceName)
	pathJSON := mustJSONString(captureObjectPath)
	ifaceJSON := mustJSONString(captureIface)
	monitorFilterJSON := mustJSONString(opts.MonitorFilter)

	return fmt.Sprintf(`// Auto-generated capture script: %s
var SCRIPT_NAME = %s;
var CAP_SERVICE = %s;
var CAP_PATH = %s;
var CAP_IFACE = %s;
var INFER_COMMAND = %v;
var INCLUDE_UNKNOWN = %v;
var CURRENT_DESKTOP_ONLY = %v;
var MONITOR_FILTER = %s;

function isManageable(w) {
  if (!w) return false;
  if (w.deleted) return false;
  if (w.specialWindow) return false;
  if (w.popupWindow) return false;
  if (w.dock) return false;
  if (w.desktopWindow) return false;
  return true;
}

function normalizeApp(app) {
  app = app ? ("" + app) : "";
  if (app.endsWith(".desktop")) app = app.slice(0, -8);
  var slash = app.lastIndexOf("/");
  if (slash >= 0) app = app.slice(slash + 1);
  return app;
}

function appFromWindow(w) {
  var app = "";
  try {
    if (w.desktopFileName) app = "" + w.desktopFileName;
  } catch (e) {}
  if (!app) {
    try {
      if (w.appId) app = "" + w.appId;
    } catch (e) {}
  }
  return normalizeApp(app);
}

function findOutputForRect(r) {
  var cx = Math.round(r.x + r.width / 2);
  var cy = Math.round(r.y + r.height / 2);
  var screens = workspace.screens;
  for (var i = 0; i < screens.length; i++) {
    var g = screens[i].geometry;
    if (cx >= g.x && cx < g.x + g.width && cy >= g.y && cy < g.y + g.height) {
      return screens[i];
    }
  }
  return workspace.activeScreen;
}

function desktopIdForWindow(w) {
  try {
    if (w.desktops && w.desktops.length > 0) {
      var d = w.desktops[0];
      if (d && d.name) {
        if (/^\d+$/.test(d.name)) {
          var desktops = workspace.desktops || [];
          for (var i = 0; i < desktops.length; i++) {
            if (desktops[i] === d) return "" + (i + 1);
          }
        }
        return "" + d.name;
      }
    }
  } catch (e) {}
  return "";
}

function isOnCurrentDesktop(w) {
  if (!CURRENT_DESKTOP_ONLY) return true;
  var curDesk = workspace.currentDesktop;
  var desks = w.desktops;
  if (!desks || desks.length === 0) return true;
  for (var i = 0; i < desks.length; i++) {
    if (desks[i] === curDesk) return true;
  }
  return false;
}

function isOnMonitor(w, fg) {
  if (!MONITOR_FILTER) return true;
  var out = findOutputForRect(fg);
  return out && out.name === MONITOR_FILTER;
}

function getMaximizedState(w) {
  if (w.fullScreen) return "";
  var h = w.maximizedHorizontally || false;
  var v = w.maximizedVertically || false;
  if (h && v) return "both";
  if (h) return "horizontal";
  if (v) return "vertical";
  return "";
}

function sanitizeTitle(title) {
  return (title || "").replace(/[^a-zA-Z0-9_-]/g, "-").replace(/-+/g, "-").replace(/^-|-$/g, "").slice(0, 40).toLowerCase() || "unknown";
}

function escapeRegex(s) {
  return s.replace(/[.*+?^${}()|[\]\\]/g, "\\$&");
}

function capture() {
  var wins = null;
  try {
    if (typeof workspace.windowList === "function") wins = workspace.windowList();
  } catch (e) {}
  if (!wins) wins = workspace.stackingOrder;

  var presets = [];
  var seq = 0;

  for (var i = 0; i < wins.length; i++) {
    var w = wins[i];
    if (!isManageable(w)) continue;

    var app = appFromWindow(w);
    var caption = w.caption ? ("" + w.caption) : "";

    if (!app && !INCLUDE_UNKNOWN) continue;

    var fg = w.frameGeometry;
    if (!isOnCurrentDesktop(w)) continue;
    if (!isOnMonitor(w, fg)) continue;

    var out = findOutputForRect(fg);
    var og = out.geometry;

    var rx = Math.round(fg.x - og.x);
    var ry = Math.round(fg.y - og.y);

    seq++;
    var baseName = app || sanitizeTitle(caption);
    var name = baseName + "-" + seq;

    var cmd = [];
    if (INFER_COMMAND && app) cmd = ["gtk-launch", app];

    var match = "";
    if (!app && caption) {
      match = "^" + escapeRegex(caption) + "$";
    }

    var p = {
      name: name,
      app: app,
      match: match,
      monitor: out && out.name ? ("" + out.name) : "",
      desktop: desktopIdForWindow(w),
      anchor: "top-left",
      maximized: getMaximizedState(w),
      fullscreen: w.fullScreen || false,
      pinned: !!(w.desktops && w.desktops.length === 0),
      geometry: {
        x: "" + rx,
        y: "" + ry,
        width: "" + Math.round(fg.width),
        height: "" + Math.round(fg.height)
      },
      command: cmd
    };

    presets.push(p);
  }

  var payload = JSON.stringify({ presets: presets });

  try {
    callDBus(CAP_SERVICE, CAP_PATH, CAP_IFACE, "Send", payload);
  } catch (e) {}

  try {
    callDBus("org.kde.KWin", "/Scripting", "org.kde.kwin.Scripting", "unloadScript", SCRIPT_NAME);
  } catch (e) {}
}

capture();
`, scriptName, scriptNameJSON, serviceJSON, pathJSON, ifaceJSON,
		opts.InferCommand, opts.IncludeUnknown, opts.CurrentDesktop, monitorFilterJSON)
}

func loadScript(conn *dbus.Conn, jsPath string, scriptName string) (string, error) {
	serviceOwner, err := kwinServiceOwner(conn)
	if err != nil {
		return "", fmt.Errorf("prepare script tracking owner: %w", err)
	}

	pending := trackedScript{
		Name:         scriptName,
		ObjectPath:   "",
		ServiceOwner: serviceOwner,
		MarkerPath:   "",
	}
	if err := writeScriptMarker(pending); err != nil {
		return "", fmt.Errorf("prepare script tracking marker: %w", err)
	}

	obj := conn.Object(dbusDestination, dbus.ObjectPath(dbusScriptingPath))

	call := obj.Call(dbusScriptingIface+".loadScript", 0, jsPath, scriptName)
	if call.Err != nil {
		if err := removeScriptMarker(pending); err != nil {
			return "", fmt.Errorf("load script: %w; remove pending marker: %w", call.Err, err)
		}

		return "", call.Err
	}

	scriptPath, pathErr := normalizeScriptPath(call.Body)

	serviceOwner, err = kwinServiceOwner(conn)
	if err != nil {
		pending.ObjectPath = scriptPath

		return "", rollbackLoadedScript(
			conn,
			pending,
			fmt.Errorf("track loaded script owner: %w", err),
		)
	}

	script := trackedScript{
		Name:         scriptName,
		ObjectPath:   scriptPath,
		ServiceOwner: serviceOwner,
		MarkerPath:   "",
	}
	if err := writeScriptMarker(script); err != nil {
		return "", rollbackLoadedScript(
			conn,
			script,
			fmt.Errorf("track loaded script object: %w", err),
		)
	}

	return scriptPath, pathErr
}

func rollbackLoadedScript(conn *dbus.Conn, script trackedScript, cause error) error {
	if err := unloadTrackedScript(conn, script); err != nil {
		return fmt.Errorf("%w; rollback unload failed: %w", cause, err)
	}

	if err := removeScriptMarker(script); err != nil {
		return fmt.Errorf("%w; rollback marker removal failed: %w", cause, err)
	}

	return cause
}

func normalizeScriptPath(body []any) (string, error) {
	if len(body) == 0 {
		return "", &ScriptPathError{Reason: "empty response"}
	}

	val := body[0]

	switch v := val.(type) {
	case string:
		return normalizeStringScriptPath(v)
	case int32, int64, uint32, uint64, int:
		return fmt.Sprintf("%s%d", scriptObjectPrefix, v), nil
	case dbus.ObjectPath:
		return normalizeDBusScriptObjectPath(v)
	default:
		return "", &ScriptPathError{Reason: fmt.Sprintf("unexpected type %T", val)}
	}
}

func normalizeStringScriptPath(v string) (string, error) {
	if strings.HasPrefix(v, scriptObjectPrefix) {
		return v, nil
	}

	if v == "" {
		return "", &ScriptPathError{Reason: "empty string response"}
	}

	return "", &ScriptPathError{Reason: fmt.Sprintf("unexpected string %q", v)}
}

func normalizeDBusScriptObjectPath(v dbus.ObjectPath) (string, error) {
	if string(v) == "" {
		return "", &ScriptPathError{Reason: "empty object path response"}
	}

	return string(v), nil
}

func runScript(conn *dbus.Conn, scriptName string, scriptPath string) error {
	if scriptPath == "" {
		obj := conn.Object(dbusDestination, dbus.ObjectPath(dbusScriptingPath))

		call := obj.Call(dbusScriptingIface+".start", 0, scriptName)
		if call.Err != nil {
			return fmt.Errorf(
				"could not start script %q via Scripting.start: %w",
				scriptName,
				call.Err,
			)
		}

		return nil
	}

	obj := conn.Object(dbusDestination, dbus.ObjectPath(scriptPath))

	call := obj.Call(dbusScriptIface+".run", 0)
	if call.Err != nil {
		call = obj.Call(dbusScriptIface+".start", 0)
		if call.Err != nil {
			return fmt.Errorf("could not run/start script %q: %w", scriptName, call.Err)
		}
	}

	return nil
}

func unloadScript(conn *dbus.Conn, scriptName string) {
	script := readScriptMarker(scriptName)
	if err := unloadTrackedScript(conn, script); err != nil {
		log.Printf("warning: unloadScript failed (marker retained for cleanup): %v", err)

		return
	}

	if err := removeScriptMarker(script); err != nil {
		log.Printf("warning: failed to remove script tracking marker: %v", err)
	}
}

func launchCommand(cmdSlice []string) (*exec.Cmd, error) {
	expanded := make([]string, len(cmdSlice))
	for i, arg := range cmdSlice {
		expanded[i] = expandEnvVars(arg)
	}

	verbosef("expanded command: %v", expanded)
	//nolint:noctx // Launcher lifetime is owned by process-group signal forwarding.
	cmd := exec.Command(expanded[0], expanded[1:]...)
	cmd.Env = filteredEnv(os.Environ(),
		"XDG_ACTIVATION_TOKEN",
		"DESKTOP_STARTUP_ID",
		"GIO_LAUNCHED_DESKTOP_FILE",
		"GIO_LAUNCHED_DESKTOP_FILE_PID",
	)

	cmd.SysProcAttr = processGroupSysProcAttr()
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("start command %q: %w", expanded[0], err)
	}

	reapCommand(cmd)

	return cmd, nil
}

func reapCommand(cmd *exec.Cmd) {
	if cmd == nil {
		return
	}

	go func() {
		if err := cmd.Wait(); err != nil {
			verbosef("command %q exited: %v", cmd.Path, err)
		}
	}()
}

func filteredEnv(env []string, drop ...string) []string {
	if len(drop) == 0 || len(env) == 0 {
		return env
	}

	dropSet := make(map[string]struct{}, len(drop))
	for _, key := range drop {
		dropSet[key] = struct{}{}
	}

	out := make([]string, 0, len(env))
	for _, kv := range env {
		eq := strings.IndexByte(kv, '=')
		if eq <= 0 {
			out = append(out, kv)
			continue
		}

		key := kv[:eq]
		if _, remove := dropSet[key]; remove {
			continue
		}

		out = append(out, kv)
	}

	return out
}

func expandEnvVars(s string) string {
	return envVarRE.ReplaceAllStringFunc(s, func(match string) string {
		return os.Getenv(strings.Trim(match, "${}"))
	})
}

func processGroupSysProcAttr() *syscall.SysProcAttr {
	attr := new(syscall.SysProcAttr)

	setpgid := reflect.ValueOf(attr).Elem().FieldByName("Setpgid")
	if !setpgid.IsValid() || !setpgid.CanSet() || setpgid.Kind() != reflect.Bool {
		return nil
	}

	setpgid.SetBool(true)

	return attr
}

func signalProcessGroups(cmds []*exec.Cmd, sig os.Signal) {
	for _, cmd := range cmds {
		if cmd == nil || cmd.Process == nil {
			continue
		}

		if runtime.GOOS == "windows" {
			_ = cmd.Process.Kill()
			continue
		}

		if cmdUsesProcessGroup(cmd) {
			processGroup, err := os.FindProcess(-cmd.Process.Pid)
			if err == nil && processGroup.Signal(sig) == nil {
				continue
			}
		}

		_ = cmd.Process.Signal(sig)
	}
}

func cmdUsesProcessGroup(cmd *exec.Cmd) bool {
	if cmd.SysProcAttr == nil {
		return false
	}

	setpgid := reflect.ValueOf(cmd.SysProcAttr).Elem().FieldByName("Setpgid")

	return setpgid.IsValid() && setpgid.Kind() == reflect.Bool && setpgid.Bool()
}

func cleanupStartedCommands(cmds []*exec.Cmd) {
	if len(cmds) == 0 {
		return
	}

	verbosef("partial launch failure: terminating %d started command(s)", len(cmds))
	signalProcessGroups(cmds, syscall.SIGTERM)
}

func shouldCleanupStartedCommands(err error) bool {
	if err == nil {
		return false
	}

	if ee, ok := errors.AsType[*ExitError](err); ok {
		return ee.Code != exitCodeInterrupted && ee.Code != exitCodeTerminated
	}

	return true
}

func waitForPlacement(timeout time.Duration, resultCh <-chan placeResult, cmds []*exec.Cmd) error {
	sigCh := make(chan os.Signal, 1)

	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
	defer signal.Stop(sigCh)

	timer := time.NewTimer(timeout)
	defer timer.Stop()

	select {
	case result := <-resultCh:
		verbosef("placement callback received: success=%v windowID=%s caption=%s geometry=%s",
			result.Success, result.WindowID, result.Caption, result.Geometry)

		return placementCallbackError(result)
	case <-timer.C:
		verbosef("timeout reached, placement may have failed")
		return placementTimeoutError(timeout)
	case sig := <-sigCh:
		signalProcessGroups(cmds, sig)

		switch sig {
		case syscall.SIGINT:
			return newExitError(exitCodeInterrupted, errInterruptedBySIGINT)
		case syscall.SIGTERM:
			return newExitError(exitCodeTerminated, errInterruptedBySIGTERM)
		default:
			return newExitError(
				exitCodeTerminated,
				fmt.Errorf("%w %v", errInterruptedBySignal, sig),
			)
		}
	}
}

func waitForSignal(cmds []*exec.Cmd) error {
	sigCh := make(chan os.Signal, 1)

	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
	defer signal.Stop(sigCh)

	sig := <-sigCh
	verbosef("received signal %v, cleaning up", sig)
	signalProcessGroups(cmds, sig)

	switch sig {
	case syscall.SIGINT:
		return newExitError(exitCodeInterrupted, errInterruptedBySIGINT)
	case syscall.SIGTERM:
		return newExitError(exitCodeTerminated, errInterruptedBySIGTERM)
	default:
		return newExitError(exitCodeTerminated, fmt.Errorf("%w %v", errInterruptedBySignal, sig))
	}
}
