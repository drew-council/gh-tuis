# AGENTS.md

Two Bubble Tea TUIs for gh-stack: `ghst` for your own stack, and `ghrv` for the pull requests that wait on your review. See [README.md](README.md) for features, keys, and development setup.

Agents MAY update this file without asking. When a change makes something here wrong, fix it in the same change. When you learn something a future agent would need, such as a workflow, a pitfall, or a convention, add it. Keep entries short.

## Layout

- `cmd/ghst`, `cmd/ghrv`: the programs. They parse flags and wire the packages below; nothing else belongs there.
- `internal/ghst`: `ghst`'s model, key handling, and rendering.
- `internal/ghrv`: `ghrv`'s model, key handling, and rendering.
- `internal/ui`: what the TUIs share: the palette and styles, panels, key hints, dialog choices, the help screen, Markdown rendering, and the clipboard and browser commands. `internal/ui/uitest` compares screens to golden files.
- `internal/desktop`: the clipboard, the browser, herdr and tmux tabs, and where reviews open.
- `internal/github`: GraphQL and REST queries: PR, CI, and reviewer state for `ghst`, the review queue and GitHub's stacks for `ghrv`.
- `internal/review`: what each PR of a review queue needs from the viewer, and how the queue groups into stacks. No I/O.
- `internal/config`: the JSON config file, and how it sets the flags a user did not pass. Each program applies it in its `PersistentPreRunE`.
- `internal/cache`: SQLite cache of GitHub results, generated with sqlc. Both programs use the same file.
- `internal/state`: SQLite store of what the user decides, such as `ghrv`'s snoozes, generated with sqlc. Unlike the cache, it keeps its file across builds.
- `internal/git`, `internal/stack`: local repository and stack state, for `ghst`.
- `internal/demo/stackdemo`: made-up stacks, for `ghst demo` and `ghst`'s rendering tests.
- `internal/demo/reviewdemo`: a made-up review queue and made-up tabs, for `ghrv demo` and `ghrv`'s rendering tests.
- `internal/appdir`: the name of the directory the config, the cache, and the state live in. All three MUST use it.

Code both TUIs need goes in `internal/ui` or `internal/desktop`, not in one TUI's package. A program MUST NOT be built from the other's packages: `ghrv` does not link `internal/stack` or gh-stack. `internal/imports_test.go` checks this; a new package only one program owns needs a line there.

Both TUIs ask `desktop.Reviews` where a review opens: a tab, the TUI's own terminal, or GitHub when the review command's program is not on PATH. It checks at the moment of the review, so installing tuicr takes effect without a restart. Tests MUST set `Reviews.Installed`, or they depend on the machine's PATH.

`ui.Markdown` runs glamour's renderer in its own goldmark pipeline, so it can show each link as a short label without a scheme, with the whole URL in an OSC 8 hyperlink. A URL printed as text wraps, and a terminal that does not get the hyperlink, such as Ghostty behind herdr, opens only the first line's part. Do not go back to `glamour.NewTermRenderer`.

A dialog that asks to pick one of several options MUST list them with `ui.Choices`, which numbers them and binds keys 1 to 9.

`ghst`'s model reads stacks through the `Local` interface and PRs through `Remote` (`internal/ghst/sources.go`). `ghrv`'s model reads its queue through its own `Remote` (`internal/ghrv/sources.go`) and opens reviews through `desktop.Reviews`. `stack.Source`, `github.Client`, and the herdr and tmux tabs are the real ones and `internal/demo` holds the fake ones. A model MUST NOT check for the demo. Add a method to an interface instead.

GitHub does not say which files are generated. `ghrv` asks the checkout through `Local`, as `ghst` does through `git.Repo`, and flags the files when their details load. Line and file counts on screen MUST come from `Model.size`, not from the PR's own totals.

`ghst` warns when the installed `gh stack` differs from the gh-stack release it was built against (`internal/stack/version.go`). That release comes from the binary's build info, not a constant. A `replace` of gh-stack by a directory has no version and turns the check off.

`ghrv` learns stacks from GitHub's stacks API, not from the local gh-stack file: the stacks are other people's. The queue's query is cheap on purpose, and `FetchReviewDetails` fetches the costly parts per PR, only when a PR's `Version` changes.

User state MUST NOT go in the cache: a build that changes the cache's schema or stored types starts a new file and deletes the old one. It goes in `internal/state`, whose schema grows by numbered migrations tracked in `PRAGMA user_version`. A shipped migration MUST NOT change; add a new file.

`ghrv` snoozes a PR or a whole stack (`review.Target`). `review.Snoozes.Apply` hides only PRs that would otherwise wait on the viewer, as `HideSnoozed`. The model reads snoozes through `SnoozeStore` with every queue load, to see other TUIs' snoozes, and writes them synchronously so the next read finds them. `snoozeSeq` drops reads that started before a local change. Tests use `reviewdemo.Snoozes`, which lives in memory.

`ghrv` claims a PR as it opens for review (`internal/ghrv/claim.go`): it requests the viewer's review, so others see the PR is taken. `Model.claims` is the one place that says which PRs need it, and a PR where another person is asked by name goes through the dialog first. The viewer's own request MUST NOT move `AskedAt`, or claiming would reset how long a PR waits. The demo `Remote` remembers requests; tests record them with `requests` in `claim_test.go`.

`ghrv` notifies the desktop of the PRs that `announce` flashes, through `Options.Notifier`. `desktop.Notifier` wraps beeep. Tests use the recording `notifier` in `notify_test.go`; they MUST NOT show real notifications.

When `ghrv` brings a PR back for re-review (`review.Classify`): GitHub drops a request by name when the person reviews, and a team's when a member reviews. CODEOWNERS requests a team again when a push touches its files, so a team request after the viewer's approval MUST NOT count as being asked again. `viewerLatestReview` includes comments, so `Mine` prefers the viewer's latest approval or change request.

## Testing

Run `go test ./...` before finishing a change.

Rendering tests SHOULD start from `demoModel` in the TUI's `render_test.go`, which loads the demo data through the real loading path on a fixed clock. Tests that assert the whole screen MUST use the package's `assertScreen`, which calls `uitest.AssertScreen`. It compares the rendered screen, without color, to `testdata/<TestName>.golden` in the TUI's package. Tests that check for one piece of text SHOULD keep using `strings.Contains`.

When a UI change is intended, rewrite the golden files:

```sh
go test ./internal/ghst ./internal/ghrv -update
```

Then read the `git diff` of `testdata` and confirm every change is intended. Never run `-update` just to make a failing test pass. Pass `-update` to those two packages only; packages without golden files reject the flag. A change to `internal/ui` can change both TUIs' goldens.

Goldens have no color, so each line starts with a mark for its background: `█` the cursor, `░` the rest of the hovered branch or stack, `▓` the cursor on a selected row, `▒` a selected row. Which color a row gets is decided in one place per TUI, the comment above `rowBg` in its `view.go`; keep it the single source.

### Looking at the UI

Goldens MUST NOT be the only check of a visual change; look at it in color too. `scripts/shot.nu` runs `ghst demo`, or `ghrv demo` with `--bin ghrv`, in a private tmux server and renders the screen to PNG with freeze. It needs the dev shell, which provides tmux, freeze, and the JetBrains Mono Nerd Font in `$GHST_SHOT_FONT`.

```sh
nix develop -c nu scripts/shot.nu start 80 50
nix develop -c nu scripts/shot.nu keys j l Space
nix develop -c nu scripts/shot.nu shot cursor
nix develop -c nu scripts/shot.nu stop
```

`ghrv` is made for a full screen, so start it wide: `nix develop -c nu scripts/shot.nu start 200 50 --bin ghrv`. `start` also takes `--args` to run something other than the demo and `--vars` to set environment variables for it.

Colors come from `ui.NewStyles(dark)`: Catppuccin Mocha when dark, Latte when light. Nothing in a TUI picks a color by hand. `theme` in the config file, `ui.Theme`, forces one; `auto` follows the terminal's `tea.BackgroundColorMsg`. Anything cached in rendered form MUST be keyed by `Styles.Dark` or redrawn when the styles change, as `ghrv`'s Markdown cache is. Look at a visual change in both flavors. tmux may not report a light background, so force the theme with a config file: write `{"theme": "light"}` to `<dir>/gh-tuis/config.json`, start with `--vars XDG_CONFIG_HOME=<dir>`, and pass `--light` to `shot` so the screen is drawn on Latte's base.

`shot` writes `tmp/shots/<name>.png`, which can be read as an image, and prints its path. `text` prints the screen as plain text and `resize` changes its size. Keys are tmux key names. freeze has no font fallback, so a glyph the font lacks, such as `↻`, shows as a box in shots but not in a terminal. freeze draws no underlines, and draws background colors a little off, so padding around a filled label can look uneven in shots. Check the escape codes before fixing spacing seen only in a shot.

People can run `go run ./cmd/ghst demo` and `go run ./cmd/ghrv demo` themselves.

## Generated and pinned files

- After changing `internal/cache/queries.sql`, `internal/cache/schema.sql`, `internal/state/queries.sql`, or `internal/state/migrations`, run `sqlc generate`. `nix flake check` fails when the generated code is stale.
- `flake.nix` builds every program under `cmd` once, in `programs`, and gives each its own package. The default package is `programs`, with all of them. A new program needs a line in `packages`.
- After changing `go.mod` dependencies, or importing a package of a dependency that nothing imported before, update `vendorHash` in `flake.nix`. Set it to `""`, run `nix build`, and copy the `got:` hash from the error. Then delete the `result` symlink the build leaves behind. A passing `nix build` does not prove the hash is right: Nix reuses the modules it built for the old hash. `nix build .#default.goModules --rebuild --no-link` fetches them again and fails on a stale hash.
- Format with `nix fmt`.
