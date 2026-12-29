# Guise — Technical Specification

A Windows 11 application, written in Go, that registers itself as the default web browser, maps incoming URLs to Chrome profiles via routing rules, and exposes a system-tray UI for editing those rules.

**Working name:** `guise` (binary: `guise.exe`)

---

## 1. Problem & behavior

When the OS hands a URL to the default browser, this app intercepts it, matches the URL against an ordered list of routing rules, and launches Chrome with the profile bound to the first matching rule. **If nothing matches, it launches Chrome with no `--profile-directory` flag**, letting Chrome fall back to its own normal behavior (the last-focused profile window).

**Canonical example**

| URL | Matched rule | Chrome launch |
|---|---|---|
| `https://github.com/foo` | `github\.com/foo` → `Profile 3` | `chrome.exe --profile-directory="Profile 3" <url>` |
| `https://github.com/bar` | (no rule matches) | `chrome.exe <url>` — Chrome's default behavior |
| `https://mail.google.com/...` | `mail\.google\.com` → `Profile 1` | `chrome.exe --profile-directory="Profile 1" <url>` |

Rules are evaluated **top to bottom, first match wins**. This ordering is the entire mental model the user needs, so the UI must make order obvious and editable.

Regex patterns are **unanchored** (see §5.3) — `github\.com/foo` matches anywhere in the URL string, so it would also catch `github.com/foobar`. Anchor with `^…$` when you need an exact boundary.

---

## 2. Architecture: one binary, three modes

The single `guise.exe` behaves differently based on how it's invoked. This is the crucial design decision — Windows invokes the *same* registered executable every time a link is clicked, so each invocation must be self-contained and self-routing.

```
guise.exe                → opened by hand (offer setup, or show the tray; §16.5)
guise.exe <url>          → ROUTE mode  (short-lived: match, launch Chrome, exit)
guise.exe --tray         → TRAY mode   (long-lived: tray icon + config editor)
guise.exe --register     → SETUP mode  (write HKCU registry entries, then exit)
guise.exe --unregister   → SETUP mode  (remove registry entries, then exit)
```

All registry writes target `HKEY_CURRENT_USER` (see §3), so **no mode ever needs administrator rights** — there is no elevation, no UAC prompt, no separate admin process. Setup runs as the normal user.

```
                        ┌──────────────────────────┐
   user clicks a link   │  Windows shell            │
   ───────────────────► │  default-browser dispatch │
                        └─────────────┬────────────┘
                                      │ guise.exe "https://github.com/foo"
                                      ▼
                        ┌──────────────────────────┐
                        │  ROUTE mode               │
                        │  1. load config           │
                        │  2. pre-rewrites (§15)    │
                        │  3. rule match (ordered)  │
                        │  4. resolve profile        │
                        │  5. delayed rewrites (§15)│
                        │  6. exec chrome.exe        │
                        │  7. exit immediately       │
                        └─────────────┬────────────┘
                                      │ chrome.exe --profile-directory="Profile 3" <url>
                                      ▼
                                   Chrome

   separately, at login:
                        ┌──────────────────────────┐
                        │  TRAY mode (autostart)    │
                        │  - tray icon + menu       │
                        │  - opens config editor    │
                        └──────────────────────────┘
```

Why split this way:
- **ROUTE mode is stateless.** Every link click spawns a fresh process that reads config from disk, matches, execs Chrome, and exits. Statelessness is the point: no shared mutable state, no "is the tray running?" dependency, no IPC between the router and anything else. (Performance is a non-issue — a Go binary reading a small JSON file and running a handful of RE2 regexes adds single-digit milliseconds; the only perceptible cost is Chrome's own launch, which you don't control. The one real foot-gun is forgetting `-H windowsgui` at build time, which would flash a console window on every click — see §8.)
- **TRAY mode is the only persistent process.** It owns the icon and the editor window. It does *not* need to be running for routing to work — routing reads config from disk on each invocation.
- **Because ROUTE re-reads config on every click, there is no config-reload problem to solve.** Edits made in the tray editor are picked up by the very next click automatically. No file watcher, no reload command, no in-memory cache to invalidate.

---

## 3. Becoming the default browser (Windows 11 specifics)

This is the part with the most platform-specific friction, so it gets its own section.

### 3.1 Registry registration (HKCU only)

Windows 11 discovers browsers through **registered application capabilities**. You write a set of registry keys, then ask the user to confirm the default via Settings (Win 11 does **not** allow programmatic silent default-browser changes — see 3.3).

Because this is a single-user personal tool, **every key lives under `HKEY_CURRENT_USER`** — Windows fully supports per-user browser registration there, and writing to HKCU needs no elevation. The mirror of the system-wide locations under HKCU is:

```
HKCU\SOFTWARE\Clients\StartMenuInternet\Guise
  (Default)                         = "Guise"
  \DefaultIcon
    (Default)                       = "C:\Path\guise.exe,0"
  \Capabilities
    ApplicationName                 = "Guise"
    ApplicationDescription          = "Routes URLs to Chrome profiles by regex"
    \URLAssociations
      http                          = "GuiseHTML"
      https                         = "GuiseHTML"
  \shell\open\command
    (Default)                       = "\"C:\Path\guise.exe\" \"%1\""

HKCU\SOFTWARE\RegisteredApplications
  Guise = "SOFTWARE\Clients\StartMenuInternet\Guise\Capabilities"

HKCU\SOFTWARE\Classes\GuiseHTML  (ProgID — the actual handler)
  (Default)                         = "Guise Document"
  \shell\open\command
    (Default)                       = "\"C:\Path\guise.exe\" \"%1\""
```

Note `HKCU\SOFTWARE\Classes` is the per-user equivalent of `HKEY_CLASSES_ROOT` (the OS merges them at runtime), so the ProgID registers there. No HKLM, no HKCR, no admin.

Key detail: **`%1` is the URL.** Windows substitutes the clicked URL into the command line. Quote it (`"%1"`) so URLs with `&`, spaces, or special chars survive. In Go, read it from `os.Args[1]`.

### 3.2 Default protocol handler ProgID

The `URLAssociations` map points `http`/`https` at a ProgID (`GuiseHTML`). The ProgID's `shell\open\command` is what actually runs. Both must agree on the path to the exe.

### 3.3 The Windows 11 limitation you must design around

Since Windows 10 1803 / Windows 11, apps **cannot** silently set themselves as the default handler — Microsoft moved this behind a user gesture to stop hijacking. Your `--register` step makes the app *eligible*; the user then has to:

- Open **Settings → Apps → Default apps → Guise → Set default**, or
- Click a link, and Windows shows a "How do you want to open this?" picker where Guise now appears.

**Spec requirement:** after `--register`, the tray app should detect it is not yet the default and surface a one-click **"Open Default Apps settings"** button that deep-links to `ms-settings:defaultapps`. Detect current default by reading the `ProgId` from **both** https handler records:

```
HKCU\SOFTWARE\Microsoft\Windows\Shell\Associations\UrlAssociations\https\UserChoice\ProgId
HKCU\SOFTWARE\Microsoft\Windows\Shell\Associations\UrlAssociations\https\UserChoiceLatest\ProgId
```

**Two ProgID layouts (#29).** Historically each key stored its choice as a plain `ProgId` *value*. Current Windows 11 builds (observed on 24H2) keep that for `UserChoice` but nest `UserChoiceLatest`'s choice one level deeper — as a `ProgId` value inside a `ProgId` *subkey* — leaving no `ProgId` value on `UserChoiceLatest` itself. Reading only the direct value then yields `""` for the very key Windows resolves clicks through, so guise must read the direct value first and fall back to the nested `…\UserChoiceLatest\ProgId\ProgId` (this is `winreg.readUCProgID`).

**Authoritative key.** Windows 11 24H2+ resolves clicks through `UserChoiceLatest` preferentially (see 3.4), so the verdict judges the **authoritative ProgID**: `UserChoiceLatest` when present, otherwise the legacy `UserChoice`. guise is default iff that ProgID's `HKCU\SOFTWARE\Classes\<ProgID>\shell\open\command` resolves to the **current** `guise.exe`. This fixes both failure modes: a stale `UserChoiceLatest` ProgID that dead-ends every click reads as *not* default even beside a healthy-looking `UserChoice = GuiseHTML` (#9), and a stale `UserChoice = ChromeHTML` left behind by Windows no longer vetoes a valid `UserChoiceLatest = GuiseHTML` that Windows is actually launching (#29). A repaired alias (3.4) whose command now launches the current `guise.exe` counts as default, since clicks reach guise. When `UserChoiceLatest` is absent the legacy `UserChoice` governs alone.

(The `UserChoice\Hash` value is intentionally tamper-protected by Windows; do **not** attempt to forge it. Read `ProgId` only to *detect* state, never to *set* it.)

### 3.4 Stale ProgIDs and `UserChoiceLatest`

Windows 11 keeps **two** handler records per scheme: the long-standing `UserChoice`, and a
newer, UCPD-protected `UserChoiceLatest` beside it:

```text
HKCU\SOFTWARE\Microsoft\Windows\Shell\Associations\UrlAssociations\<scheme>\UserChoice
HKCU\SOFTWARE\Microsoft\Windows\Shell\Associations\UrlAssociations\<scheme>\UserChoiceLatest
```

After certain updates (e.g. a Patch Tuesday reboot) Windows can begin resolving clicks via
`UserChoiceLatest` instead of `UserChoice`. If an **earlier** registration of this tool — under a
different name, e.g. `URLRouterHTML` from before the urlrouter→guise rename — is still named there,
and that ProgID's `shell\open\command` points at a binary that has since been deleted, every click
dead-ends with "Application not found" **before guise is ever invoked** (so nothing appears in
`guise.log`). Apps **cannot** write `UserChoiceLatest` (UCPD-protected, like `UserChoice\Hash`), so
the only self-service remedy is to repair the *ProgID's class*.

**Spec requirement:** `--register` and tray startup run a repair pass (`winreg.RepairStaleDefaults`)
that, for `http` and `https`, reads the ProgID named by both `UserChoice` and `UserChoiceLatest`,
and for any non-`GuiseHTML` ProgID whose `HKCU\SOFTWARE\Classes\<ProgID>\shell\open\command` points
at a missing exe, rewrites that command to launch the current `guise.exe` — turning the stale ProgID
into a working alias. "Missing" must be certain: an absolute path to an `.exe` that is not found on a
volume that is reachable. A bare name, an unparseable command, an access error or an offline drive
leaves the class alone. It is scoped to ProgIDs that already have an HKCU class command, so
system-managed ProgIDs in HKLM (`ChromeHTML`, `MSEdgeHTM`) are never hijacked, and it fails soft
(per-ProgID errors are logged and skipped — never block registration or routing).

### 3.5 Default-browser watchdog (TRAY)

The repair pass in 3.4 runs once, at `--register` and at tray startup. But Windows 11 reverts the
default browser *at runtime too*: `UserChoice`/`UserChoiceLatest` hash protection, the UCPD driver,
and Patch-Tuesday scheduled tasks silently repoint the default back to Edge after a reboot, and link
clicks then start failing with no signal. So the tray also runs a **proactive, recurring watchdog**
that catches the reversion after it happens and surfaces it, instead of the user discovering it only
when links stop working (#14).

**Where it runs — TRAY only.** Like the update check (§14.1) and the §6.1 status poll, the watchdog
lives exclusively in the long-lived tray; ROUTE (§2) stays the stateless, IO-free hot path. In fact
the watchdog *is* the §6.1 status poll: the same periodic `winreg.HealthCheck` read drives both the
menu indicator and the reversion detection, so there is one registry read, not two.

**Health verdict.** `winreg.HealthCheck(exe)` reads the same two https keys as `IsDefault` (3.3) and
returns one of three states:

- **`HealthDefault`** — guise is the working https handler (identical to `IsDefault` true).
- **`HealthRepairable`** — not default, but the active handler names a **repointable** ProgID: one
  with an `HKCU\SOFTWARE\Classes\<ProgID>\shell\open\command` that is `GuiseHTML` itself, launches
  another copy of `guise.exe`, or launches an exe known to be deleted (3.4). An HKCU class alone is not
  enough, because per-user installs of Firefox and Chrome register there too. Repointing that class at the current `guise.exe` — all HKCU, no elevation — restores clicks.
- **`HealthNotDefault`** — the chosen handler is **foreign**: a system ProgID like `MSEdgeHTM`
  (defined in HKLM, which apps cannot repoint) or another browser's working per-user class (which
  guise must not repoint). The user must re-choose guise.

Only the authoritative ProgID (3.3) decides the verdict. A foreign legacy `UserChoice` beside a
`UserChoiceLatest` naming guise neither breaks routing nor blocks repair (#29).

**Spec requirement.** On a runtime **healthy → broken** transition (and only that edge, so a
persistently-broken state never re-nags), the tray raises an **actionable notification** (§10). The
recovery lever is `recoverDefault`, shared with a click on the "Default browser: No — click to fix"
menu item:

- On `HealthRepairable`, `winreg.Repair(exe)` repoints every repointable ProgID named by the https
  `UserChoice`/`UserChoiceLatest` keys at the current exe (HKCU only), then re-verifies. Unlike 3.4's
  `RepairStaleDefaults`, `Repair` also corrects `GuiseHTML` itself when its class points at an old
  path — the goal is to make the *active* handler launch this exe — and corrects an existing-but-wrong
  `guise.exe` target, not only a vanished one. It skips ProgIDs with no HKCU class (system handlers)
  and classes launching another installed program, so it can never hijack another browser.
- On `HealthNotDefault`, or when a repair doesn't stick, the action deep-links to
  `ms-settings:defaultapps` (3.3) — the only non-elevated recourse for a foreign handler.

Like routing (§2) and the updater (§14.4), the watchdog **fails soft**: a `HealthCheck`/`Repair`
error is logged (§9) and never takes the tray down, and an unreadable state is treated as "no clean
signal" (it neither flips the indicator's verdict nor counts as a reversion).

---

## 4. Chrome profile resolution

### 4.1 How Chrome profiles map

Chrome launches a specific profile via:

```
chrome.exe --profile-directory="Profile 3" "https://github.com/foo"
```

The `--profile-directory` value is the **on-disk folder name** (`Default`, `Profile 1`, `Profile 2`, …) — *not* the friendly display name the user sees in Chrome. The app must bridge friendly-name → directory-name.

### 4.2 Discovering available profiles

Read Chrome's `Local State` file (JSON) at:

```
%LOCALAPPDATA%\Google\Chrome\User Data\Local State
```

The relevant slice:

```json
{
  "profile": {
    "info_cache": {
      "Default":   { "name": "Personal", "gaia_name": "..." },
      "Profile 1": { "name": "Work",     "gaia_name": "..." },
      "Profile 3": { "name": "foo",      "gaia_name": "..." }
    }
  }
}
```

So `info_cache` maps **directory name → { friendly name }**. The tray editor uses this to present a dropdown of friendly names while storing the directory name in config. Re-read on editor open so newly-created profiles appear.

`info_cache` also carries, per directory, the signed-in account's `user_name` (the account **email**, e.g. `joe@acme.com`) and, for Google Workspace accounts, a `hosted_domain` (e.g. `acme.com`; consumer/Gmail accounts store the sentinel `NO_HOSTED_DOMAIN`, normalized to empty). `chrome.ResolveAccount(email, hostedDomain)` builds the reverse index — **account → current directory** — so a rule can bind to a profile by account instead of by the brittle directory name (#22, §5.2). Email takes precedence over hosted domain; matching is case-insensitive; and a hosted-domain lookup falls back to the part after `@` in the email when Chrome recorded no `hosted_domain`. Profiles are searched in discovery order (`Default`, then `Profile N`), so the first match wins when several share a domain. Crucially, `ResolveAccount` returns *not found* when Local State is unreadable — unlike `ProfileExists`, which trusts a configured directory on read failure — because an account binding has no literal directory to fall back to, so it must fail closed to Chrome default (§10).

### 4.3 Locating chrome.exe

Resolution order (first found wins):
1. Explicit `chrome_path` in config, if set.
2. `App Paths\chrome.exe` registry key → `(Default)`. Check `HKCU\SOFTWARE\Microsoft\Windows\CurrentVersion\App Paths\chrome.exe` first (per-user Chrome installs), then `HKLM\...` (machine-wide installs) — both are read-only lookups, no elevation needed.
3. Common fallbacks: `%ProgramFiles%\Google\Chrome\Application\chrome.exe`, `%ProgramFiles(x86)%\...`, `%LOCALAPPDATA%\Google\Chrome\Application\chrome.exe`.

---

## 5. Configuration

### 5.1 Location

```
%APPDATA%\Guise\config.json
```

`%APPDATA%` (roaming) so it follows the user; no elevation needed to write it.

### 5.2 Schema

```json
{
  "version": 1,
  "chrome_path": "",
  "rules": [
    {
      "id": "uuid-or-stable-key",
      "enabled": true,
      "pattern": "github\\.com/foo(/|$)",
      "profile_directory": "Profile 3",
      "incognito": false,
      "comment": "GitHub foo org → foo profile"
    },
    {
      "id": "...",
      "enabled": true,
      "pattern": "mail\\.google\\.com",
      "profile_directory": "Profile 1",
      "comment": "Gmail → Work"
    }
  ]
}
```

An optional `"rewrites"` array (§15) sits alongside `"rules"`; it is omitted from the file until a rewrite is added, so existing configs are untouched:

```json
{
  "rewrites": [
    { "id": "...", "enabled": true, "find": "x.com", "replace": "xcancel.com", "delayed": false, "comment": "open X via xcancel" }
  ]
}
```

Field notes:
- The file is UTF-8. A leading byte order mark is accepted, since Windows editors and PowerShell 5.1 add one.
- `rules` order **is** evaluation order.
- `match` (optional) selects how to interpret `pattern` (§5.3). Accepted values are `regex`, `host`, `prefix` and `wildcard`. An omitted or empty value keeps the original `regex` behavior. Existing rules need no migration.
- `profile_directory` stores the *directory* name (e.g. `Profile 3`); the editor shows the friendly name.
- `profile_match` (optional, #22) binds the rule to a profile by **Google account** instead of by `profile_directory` — an object with `email` (exact account email) and/or `hosted_domain` (Workspace domain), e.g. `{ "email": "joe@acme.com" }` or `{ "hosted_domain": "acme.com" }`. It is resolved to the current directory at route time via `chrome.ResolveAccount` (§4.2), so it survives Chrome renumbering profiles across machines. When present (a non-empty `email` or `hosted_domain`) it **takes precedence** over `profile_directory`; an account that resolves to no current profile (removed, or Local State unreadable) drops to Chrome default exactly like a vanished directory (§10, fail-closed). `email` is consulted before `hosted_domain`. Omitted from the file when unset, so existing configs are untouched.
- `incognito` opens the matched URL in a private window (`--incognito`). Combined with `profile_directory` it opens an incognito window for that profile; with no profile it is just `--incognito <url>`. It is independent of the profile fallback (a vanished profile still launches incognito). Omitted from the file when false, so existing configs are untouched.
- `source` optionally constrains the rule to clicks that originated from a particular application — a case-insensitive substring matched against the originating process's image name, e.g. `"slack"` matches `Slack.exe` (§5.4). Absent/empty = match any source. A rule with both `pattern` and `source` requires **both** to match (AND); a rule with only `source` matches any URL from that app. Omitted from the file when empty, so existing configs are untouched.
- `chrome_path` empty = auto-detect (§4.3).
- There is no default-profile field. When no rule matches, Chrome launches with no profile flag (§5.3).
- `rewrites` are literal find/replace URL transforms applied in list order; `delayed` controls whether a rewrite runs before (default) or after profile matching (§15).

### 5.3 Matching semantics (the behavioral contract)

1. Iterate `rules` in order.
2. Skip if `enabled == false`.
3. Validate the mode and pattern as each rule is reached. Log and skip unknown modes or invalid patterns. A blank pattern requires a source predicate (§5.4). Skip rules with neither predicate.
4. The first rule satisfying both the URL and source constraints wins.
5. **No match → launch `chrome.exe <url>` with no `--profile-directory` flag**, deferring to Chrome's own default behavior.

The URL predicate uses the URL after pre-match rewrites (§15).

- **regex** searches anywhere in the full URL using Go RE2, case-sensitive unless changed with `(?i)`. Backreferences are unsupported. For example, `github\.com/foo` also matches `github.com/foobar`. Use `github\.com/foo(/|$)` to require a boundary.
- **host** uses `net/url` to extract the hostname, ignoring credentials and port. Enter a bare hostname or IP address. Hostnames may contain underscores. Both the pattern and the URL hostname undergo IDNA lookup normalization so Unicode and punycode spellings match. DNS names match case-insensitively at a label boundary, ignoring a trailing dot. Thus `github.com` includes `gist.github.com` and excludes `notgithub.com`. IP addresses match exactly. Only the authority is parsed after trimming surrounding whitespace. Invalid escapes in the path, query or fragment have no effect on host matching. A missing or invalid host cannot match.
- **prefix** compares a literal, case-sensitive prefix of the full URL, including the scheme.
- **wildcard** matches the entire URL case-sensitively. `*` matches zero or more characters and `?` matches exactly one, including slashes. Every other character is literal. For example, `*.github.com/*` matches `https://gist.github.com/a/b`. The router compiles this glob to anchored RE2.

Control characters are invalid in host, prefix and wildcard patterns.

### 5.4 Source-app matching (#16)

A rule may additionally match on the **source application** that produced the click — e.g. "every link from Slack → Work profile" regardless of the URL. The optional `source` field is a **case-insensitive substring** matched against the originating process's image name (`"slack"` matches `Slack.exe`).

Semantics (extends §5.3):
- A rule with both `pattern` and `source` requires **both** to match (logical AND).
- A rule with only `source` (blank `pattern`) matches **any URL** from that app. This is the one case where a blank pattern is *not* inert — the source predicate makes the rule meaningful. A rule with neither `pattern` nor `source` stays inert (an empty regex must never hijack all routing).
- A sourceless rule (the common case) is unaffected by the source, so existing configs behave identically.

**Resolving the source — keep ROUTE stateless (§2).** ROUTE is a fresh, short-lived process per click, so source identity is derived from the live process tree at launch, not from any resident state. When Windows runs `guise.exe <url>`, the parent process is the app that opened the link (or an OS shell broker). The lookup (`internal/source`) snapshots the process table (`CreateToolhelp32Snapshot`) and walks up from this PID toward the root, returning the first ancestor whose image name is *not* a known broker.

**Known-broker caveat.** The *immediate* parent is often not the originating app: clicks frequently arrive via `explorer.exe`, `ApplicationFrameHost.exe`, `RuntimeBroker.exe`, `svchost.exe`, `dllhost.exe`, `sihost.exe`, or `openwith.exe`. These are skipped while walking up (along with `guise.exe` itself), so the reported source is the real app above the broker chain. The walk is depth-bounded (and stops at a self-referential root PID) so PID reuse can never loop it.

**Best-effort and fail-open.** If the source cannot be determined (parent already exited, only brokers up to the root, snapshot failed, or non-Windows), the lookup returns `""`. An empty source can never satisfy a `source` predicate, so such a rule is simply skipped and matching continues to the next rule — **a click is never blocked** because the source was unknown.

The Win32 snapshot lives in `internal/source/source_windows.go` with a matching `_other.go` stub (platform-split convention); the tree-walk and broker-skipping logic is pure and cross-platform tested. The resolved source is computed **once** per ROUTE invocation and injected into `Match` as an argument (same seam pattern as `startProcess`), so matching stays pure and the editor's "Test URL" preview can simulate a source.

---

## 6. System tray UI

### 6.1 Tray menu (right-click)

```
Guise
─────────────────
✓ Default browser: Yes        (or "No — click to fix")
Edit rules…
Open config folder
─────────────────
Start at login        [toggle]
Quit
```

- **Default browser status** — live indicator from §3.3 detection, polled so it tracks changes made in Settings without a restart. The same poll is the §3.5 watchdog: a runtime healthy→broken transition raises an actionable notification. If "No", clicking the item runs `recoverDefault` (§3.5) — it repoints a stale guise ProgID class (HKCU) when it can, otherwise opens `ms-settings:defaultapps`.
- **Edit rules…** — opens the editor window (§6.2).
- **Open config folder** — opens `%APPDATA%\Guise\` in Explorer for manual edits or log inspection.
- **Start at login** — toggles the autostart registry value (§7).

(URL testing lives in the rule editor's "Test URL" field (§6.2), not the tray menu.)

(There is deliberately no "Reload config" item: routing re-reads config on every click, and the editor re-reads on open, so there is no stale in-memory state to refresh.)

### 6.2 Rule editor window

A simple table-driven editor. Columns: `↑↓ (reorder) | Enabled | Pattern | Profile (dropdown) | Comment | Test | Delete`. Plus:
- "Add rule" button.
- Chrome path field (with auto-detect + browse).
- The URL match dropdown selects the mode (§5.3). The editor validates the pattern inline using the router’s validator.
- An "Open in incognito" checkbox in the selected-rule detail pane: when set, a matched URL launches with `--incognito` (combined with the profile flag when a profile is chosen).
- A "Source app (optional)" field in the selected-rule detail pane: a case-insensitive substring of the originating process image name (§5.4), e.g. `slack`. Blank = match any source.
- A "Match by account" dropdown in the selected-rule detail pane (#22, §5.2): binds the rule to a profile by Google account (email/Workspace domain) instead of the on-disk directory, storing `profile_match` and overriding the "Profile" dropdown when set. It lists every signed-in discovered profile (by email) plus any account a rule already binds to that Chrome no longer reports, so an existing binding round-trips. Index 0 ("use the profile above") defers to the directory binding.
- A "Test URL" field at the top, with an adjacent "from app" field that simulates the originating app so a source-matching rule previews meaningfully (blank = source undeterminable): type a URL and the matching row highlights (or it reports "no match → Chrome default"). The preview shows `[incognito]` when the matched rule opts in, so it's visible before a real click. It identifies the winning rule by row number and mode, or shows “source only” for a blank pattern.
- Save writes config.json atomically (write temp file in same dir, `os.Rename`).

No default-profile control — the no-match case is fixed behavior (launch Chrome with no profile flag) and needs no configuration.

### 6.3 GUI libraries (decided)

| Need | Library | Notes |
|---|---|---|
| Tray icon + menu | `github.com/getlantern/systray` | Mature, minimal, Windows-friendly. |
| Editor window | `github.com/lxn/walk` | Win32-native: small binary, native Windows look, good table/grid support. |

Decided on **`systray` + `walk`**. Both are Win32-native, keeping the binary small and the UI looking like a real Windows app. Cross-platform is explicitly out of scope, so the heavier alternatives (e.g. Fyne) were rejected — see §13.

---

## 7. Autostart (tray at login)

Toggle a value under:

```
HKCU\SOFTWARE\Microsoft\Windows\CurrentVersion\Run
  Guise = "\"C:\Path\guise.exe\" --tray"
```

HKCU = no elevation. Only the **tray** autostarts; routing needs nothing resident.

---

## 8. Build & packaging

- **Module:** `module guise`, Go 1.22+.
- **Build:** `GOOS=windows GOARCH=amd64 go build -ldflags "-H windowsgui" -o guise.exe`
  - `-H windowsgui` suppresses the console window — essential, or every link click flashes a black box. This is the single most important build detail.
- **Manifest:** embed an application manifest requesting `asInvoker` (run as the normal user — never elevate, since all registry writes are HKCU). Mark the app per-monitor-DPI-aware here too (§10). Bundle the manifest and tray icon via a `.syso` (`github.com/akavel/rsrc`) or `go:embed`.
- **Icon:** embed a `.ico`; reference it in `DefaultIcon` and the tray.
- **Install:** because nothing needs elevation, install can be trivial — drop `guise.exe` in `%LOCALAPPDATA%\Programs\Guise\` and run `guise.exe --register`, all as the normal user. An Inno Setup script is nice-to-have for the copy + register + autostart steps, but a plain "copy the exe, run `--register` once" is sufficient. No MSI, no UAC, no admin install required.
- **Code signing:** `release.yml` signs `guise.exe` with Azure Artifact Signing (Authenticode, SHA-256, RFC 3161 timestamp) through a keyless OIDC login, verifies the signature, and only then computes `guise.exe.sha256`, since signing changes the file. Signing is skipped with a warning while the `release` environment has no `AZURE_SIGNING_ACCOUNT` variable; once it is set, a signing failure stops the release. Local and CI builds are unsigned. Setup: `packaging/signing/README.md`.
- **winget:** guise is published to the Windows Package Manager as a **portable** package (`jjshanks.guise`), since it ships as a bare `.exe` rather than an MSI. winget drops the exe under `%LOCALAPPDATA%\Microsoft\WinGet\Packages\…` and a `guise` shim on its Links dir (PATH) — still HKCU-only, no elevation. The portable type does **not** run `--register`, so registering as the default browser stays the same manual one-time step as above. The manifests live in `packaging/winget/`; pushing a stable `v*` tag auto-opens a `microsoft/winget-pkgs` version-bump PR (`.github/workflows/winget.yml`, see `packaging/winget/README.md`). Never add an elevated/MSI install path.

---

## 9. Logging & diagnostics

- Log file: `%APPDATA%\Guise\guise.log` (rotated, small).
- ROUTE mode logs: timestamp, input URL, matched rule id (or "default"), resolved profile, the resolved source app (`source=`, empty when undeterminable, §5.4), chrome path, launch result. One line per click.
- This log is the primary debugging surface — when a link opens in the "wrong" profile, the log shows exactly which rule won.

---

## 10. Edge cases to handle

| Case | Required behavior |
|---|---|
| Empty URL argument (`guise.exe ""`), e.g. Windows opening the default browser without a link | Launch Chrome with no URL and no profile flag (just opens Chrome normally). |
| No argument at all (double-click) | Offer setup, or make sure the tray is running (§16.5). |
| Chrome not installed / path unresolved | Show a Windows notification; fall back to nothing (don't crash silently). |
| `profile_directory` no longer exists | Launch with no profile flag (Chrome default) and warn in log + next tray open. |
| Malformed config.json | Load last-good in-memory copy if available; otherwise route everything with no profile flag (Chrome default) and surface an error in the tray. Never block routing on bad config. |
| Two Chrome windows race | Fine — Chrome dedupes by profile; passing a URL to an already-running profile opens a tab. |
| Non-http(s) scheme handed to us | Pass through to Chrome unchanged. |
| Source app undeterminable (broker chain, parent exited) | A `source` rule's predicate is left unsatisfied; the rule is skipped and matching continues. Never block the click (§5.4). |
| Very long / weird URLs | Always pass via argv (`"%1"`), never via a shell string, to avoid quoting injection. |
| Multiple monitors / DPI | Editor window must be per-monitor-DPI-aware (manifest setting, §8). |

---

## 11. Milestones (suggested build order)

1. **ROUTE core** — hardcode one rule, prove `guise.exe <url>` launches the right Chrome profile. (Validates the whole premise fastest.)
2. **Config loader + matcher** — JSON + ordered unanchored RE2 matching + no-match-means-no-flag fallback + a "test URL" function (no GUI).
3. **Registration** — `--register`/`--unregister`, default-state detection, deep-link to settings.
4. **Tray** — icon, menu, default-browser status indicator.
5. **Editor window** — table CRUD, reorder, profile dropdown from `Local State`, atomic save, live validation.
6. **Autostart + packaging** — Run key toggle, manifest, icon embed, installer.

Each milestone is independently testable; 1–2 give you a working router from the command line before any UI exists.

---

## 12. Minimal reference: the ROUTE-mode heart

Pseudo-Go for the part everything else orbits around:

```go
func route(url string) error {
    cfg := loadConfigOrLastGood()       // never fatal

    original := url                     // the URL as clicked
    rule := "default"                   // matched rule id, or "default" on no match

    // Pre-rewrites run before matching (§15): both the match and the launched URL
    // see the rewritten string. applyRewrites is a literal find/replace over the
    // enabled rewrites whose `delayed` flag is false; an empty list is a no-op.
    url, _ = applyRewrites(cfg.Rewrites, url, false /*delayed*/)

    result := Match(cfg, url, source.Current()) // ordered predicates (§5.3–5.4)
    profileDir := result.ProfileDirectory
    if result.Matched {
        rule = result.Rule.ID
    }
    // A vanished or syntactically invalid profile falls back to Chrome default (§10).

    // Delayed rewrites run after matching (§15): they change the launched URL
    // without affecting which profile was chosen.
    url, rewrites := applyRewrites(cfg.Rewrites, url, true /*delayed*/)

    chrome := resolveChromePath(cfg)     // §4.3
    var args []string
    if profileDir != "" {
        args = append(args, "--profile-directory="+profileDir)
    }
    if incognito {                               // matched rule's incognito flag (§5.2)
        args = append(args, "--incognito")       // distinct argv entry; combines with profile
    }
    if url != "" {
        args = append(args, url)
    }
    err := exec.Command(chrome, args...).Start() // Start, not Run — don't wait
    // One consolidated line per click (§9): which rule won, where it routed, and
    // the final URL plus the rewrites that produced it.
    log.Printf("routed url=%q final=%q rule=%q profile=%q incognito=%v rewrites=%v chrome=%q",
        original, url, rule, profileDir, incognito, rewrites, chrome)
    return err
}
```

In the real code (`internal/router`) the pre-rewrite → match → fallback → delayed-rewrite sequence is a single pure function, `Resolve`, that both `Route` and the editor's "Test URL" preview call, so the preview can never drift from a real click. Three things this encodes: the no-match path deliberately leaves `profileDir` empty so the `--profile-directory` flag is *omitted entirely* (Chrome's default behavior); rewrites (§15) bracket the match — non-delayed before, delayed after; and `exec.Command(...).Start()` (not `Run()`) fires Chrome and lets ROUTE mode exit immediately rather than lingering as Chrome's parent.

---

## 13. Rejected alternatives (so we don't relitigate)

**A Chrome extension instead of an external binary.** Considered and rejected — it cannot do the job at any of the three requirements:
- *Be the default browser:* an extension is code running inside an already-launched Chrome. It has no way to register an executable as a Windows URL handler, so it can never receive links clicked in other apps (Slack, email, etc.). The default-browser requirement alone disqualifies it.
- *Route between profiles:* this is the fatal one. Extensions are sandboxed **per profile** and have no API to see, message, or launch another profile. There is no `tabs.moveToProfile()` and there won't be — cross-profile isolation is the whole point of profiles. The core feature is structurally outside what an extension can do.
- *Tray + config:* extensions get a toolbar popup, not a Windows tray icon.
- Even the "native messaging" hybrid (extension → external native host) was rejected: it still requires the external binary to do all the real work, still can't catch out-of-Chrome links (so you'd need to be the default browser *anyway*), and only handles the subset of links originating inside Chrome. It adds a moving part and buys nothing. The clean insight: routing must happen **upstream of Chrome**, at the OS handoff — which only an external default-browser binary sits at.

**HKLM (machine-wide) registration.** Rejected in favor of HKCU-only. This is a single-user personal tool; per-user registration under `HKCU` is fully supported by Windows for browser defaults and needs no elevation, which removes the entire admin-mode / UAC / elevated-installer apparatus.

**A configurable default profile for the no-match case.** Rejected. When no rule matches, the app launches Chrome with no `--profile-directory` flag and lets Chrome do its normal thing (last-focused profile window). This matches the existing mental model and removes a config field and an editor control.

**Fyne (or other cross-platform GUI).** Rejected. Cross-platform is out of scope; `walk` gives a smaller, more native-feeling Windows binary.

**Config hot-reload / file watcher / "Reload config" menu item.** Rejected as solving a non-problem. ROUTE mode re-reads config from disk on every single click (it's a fresh process each time), and the tray editor re-reads on open. There is never stale in-memory config to refresh.

**Anchored-by-default matching.** Rejected in favor of unanchored. Unanchored is more convenient for the common case of host/path fragments; the documented trade-off (a pattern matching more broadly than intended) is surfaced by the editor's test panel rather than prevented by forcing anchors.

---

## 14. Auto-update (checking GitHub releases)

The tray keeps itself current by checking the project's GitHub Releases for a newer build and installing it on the user's confirmation. Releases are tag-driven (see §8 / `release.yml`): pushing a `vX.Y.Z` tag publishes a `guise.exe` asset plus a `guise.exe.sha256` checksum, and `internal/version` carries the running build's tag. The updater compares the two.

### 14.1 Where it runs — TRAY only

The check lives **exclusively in TRAY mode**, never ROUTE. ROUTE is the stateless hot path (§2): it must stay fast, do no network I/O, and add nothing to a link click. The tray is the one long-lived process and the natural home for a periodic background task. This mirrors the existing default-browser status poll (§6.1).

### 14.2 The flow: check → download → verify → apply

1. **Check.** Query `GET https://api.github.com/repos/jjshanks/guise/releases/latest`. This endpoint returns the newest **stable** release — GitHub excludes pre-releases and drafts — so hyphenated tags (`v1.2.3-rc1`) never surface (decided: stable only). A `User-Agent` header is sent (GitHub requires one).
2. **Compare.** `IsNewer(current, latest)` parses both as clean release tags (`vMAJOR.MINOR.PATCH`) and compares numerically. A development build — the `dev` default, a `git describe` "ahead of tag" string like `v1.2.3-5-gabc1234`, or any build with `+metadata` — is **not** a release tag, so it never reports an available update and never even hits the API on a background tick. Developers are not nagged to "update" to an older published tag.
3. **Download + verify.** Fetch the `guise.exe` asset into the directory holding the running exe, streaming it through a SHA-256 hasher, and compare against the digest in the release's `guise.exe.sha256` asset. **A mismatch is a hard failure**: the partial file is deleted and nothing becomes installable. The verified file is named `guise.exe.new` so it can never clobber the running `guise.exe`.
4. **Apply (on the user's click).** Decided behavior: **download automatically, install on one click.** When a verified update is ready, the tray reveals an "Install update vX.Y.Z" menu item and posts a Yes/No notification: **Yes** performs the swap and relaunches immediately; **No** defers — the running version stays in use and the "Install update vX.Y.Z" menu item remains available to apply later (clicking it then asks its own Yes/No confirm). Either way the apply step is explicitly user-driven; nothing is replaced without a Yes.

### 14.3 Replacing a running, registered binary (Windows)

The exe path is baked into the HKCU default-browser registration (§3), so it must stay stable across an update — re-registering on every update would be fragile. Windows forbids overwriting a running image but **permits renaming it**, so the swap is two renames in the same directory:

1. Move the running `guise.exe` aside to `guise.exe.old`.
2. Move `guise.exe.new` into `guise.exe` (the registered path — unchanged).
3. Launch the new `guise.exe --tray --after-update`, then quit this instance. Only this replacement retries the singleton lock for up to 10 seconds while the old tray exits. If the launch fails, move the download back to `guise.exe.new` and restore the original executable. If restoring the original fails, try to put the replacement back at the registered path.

If step 2 fails, step 1 is rolled back so the registered path always resolves to a working binary. The leftover `guise.exe.old` cannot be deleted by the outgoing process (it is the image still executing); the **next** tray startup removes it (best-effort: it may take one more start if the old process is still exiting).

### 14.4 Toggle, cadence, and failing soft

- **Toggle.** A `"auto_update"` config field (absent ⇒ enabled) backs a tray checkbox, "Check for updates automatically." A manual "Check for updates now…" item is always available regardless of the toggle and reports its outcome (up to date / downloaded / error / "development build").
- **Cadence.** One check at tray startup, then every 24 h while running. Releases are infrequent, so this keeps API traffic negligible; GitHub's unauthenticated rate limit is far above what a daily check needs.
- **Fail soft.** Like routing (§2), the update path never takes the tray down. Network errors, API failures, and checksum mismatches are logged (§9) and, for a *manual* check, shown to the user; a *background* check stays silent unless an update is actually ready. Only the explicit user-driven Apply step replaces the binary.

### 14.5 winget-installed copies defer to `winget upgrade`

When guise is installed through the Windows Package Manager (§8), the package — not guise — owns the binary's lifecycle, and a rename-in-place swap (§14.3) would desync winget's tracking. So a winget-managed copy **stands down** from self-updating: `updater.IsWingetManaged` detects the install by the `…\Microsoft\WinGet\Packages\…` segment in the running exe's path, and the tray's update check returns early before any API call or download — a *manual* check tells the user to run `winget upgrade jjshanks.guise`; a *background* check stays silent. The detection is pure path logic, so it lives in the cross-platform `internal/updater` (not a `_windows` file). A hand-installed copy is unaffected and keeps the §14.2 flow.

---

## 15. URL rewrites

A **rewrite** is a literal find-and-replace transform applied to the URL on its way to Chrome. The canonical use is host substitution — open every `https://x.com/...` link as `https://xcancel.com/...` — but Find/Replace operate on any substring, so path and query edits work too (e.g. strip a tracking parameter, or swap `/old/` for `/new/`).

Rewrites are a **separate config list from routing rules** (`"rewrites"`, alongside `"rules"`), not a variant of `Rule`. They answer a different question — *what URL should open* — than rules, which answer *which profile opens it*. Keeping them separate leaves the §5.3 matching contract untouched.

### 15.1 Semantics

1. **Literal, not regex.** Find/Replace are plain substrings; every occurrence of Find is replaced (`strings.ReplaceAll`). This is the deliberate MVP scope — regex rewrites can come later without changing the config shape (a future `"regex": true` flag).
2. **Chained, not first-match-wins.** Every enabled rewrite is applied in list order, each operating on the previous one's output. Two rewrites can therefore compose (swap the host, then strip a param). Order is editable in the tray, like rule order.
3. **Inert when blank.** A rewrite with an empty Find is skipped — an empty search string would splice Replace between every character. (The editor warns, mirroring the blank-pattern warning for rules.) A Find that simply does not occur in the URL is a harmless no-op.
4. **Disabled rewrites are skipped**, like disabled rules.

### 15.2 Timing: before vs after profile matching

Each rewrite carries a `"delayed"` flag that decides when it runs relative to profile selection:

| `delayed` | When it runs | Profile is chosen from | Chrome opens |
|---|---|---|---|
| `false` (default) | **before** matching | the **rewritten** URL | the rewritten URL |
| `true` | **after** matching | the **original** URL | the rewritten URL |

The default (before) is what you want for the `x.com → xcancel.com` case: you generally also want any `xcancel.com` routing rule to see the rewritten host. The delayed option exists for the case where the rewrite would otherwise change *which* profile a URL routes to — there you match on the original URL, then rewrite the URL that actually launches.

ROUTE order is therefore: **load config → apply non-delayed rewrites → match rules → apply delayed rewrites → launch**. The matcher and the launcher both run unchanged; rewrites only transform the string flowing between them.

### 15.3 Where it lives

The transform is a pure function in `internal/router` (`ApplyRewrites`), shared by ROUTE mode and the editor's "Test URL" preview (which now runs the full pre-rewrite → match → delayed-rewrite pipeline, so the preview matches a real click). It stays out of the hot path's failure modes: rewriting never errors, never blocks routing, and an absent/empty `"rewrites"` list routes exactly as before. The per-click log line (§9) gains `final=` (the launched URL) and `rewrites=` (the IDs that actually fired) so a rewritten URL is debuggable.

### 15.4 Editor

The rule editor (§6.2) gains a **Rewrites** tab beside **Rules**: a reorderable table (On / Find / Replace / When / Comment) with the same Add/Delete/Move controls, and a detail pane with Enabled, Find, Replace, an "Apply after profile match (delayed)" checkbox, and Comment. The shared Test URL field at the top reflects rewrites and rules together.

---

## 16. One-command setup (`--setup`)

`guise --setup` collapses onboarding into a single command. Without it a new user must copy the exe, run `--register`, run `--tray`, then open Windows Settings to pick the default browser. `--setup` automates everything that *can* be automated and hands the user directly to the one step Windows 11 forbids automating. It is the install path winget, the README, and launch posts point at, so it must be reliable and **idempotent**.

It is a SETUP-family mode dispatched in `main_windows.go`, alongside `--register`/`--unregister`. Like them it runs entirely under **HKCU — no elevation, no UAC** (the hard invariant, §2, §3). It is **fire-and-exit**: it performs its steps, hands off to the long-lived tray, and exits 0 rather than staying resident.

### 16.1 The steps

Performed in order, each idempotent and **fail-soft** (a failed step is logged and surfaced, and independent steps still run):

| # | Step | Reuses |
|---|---|---|
| 1 | Register the HKCU default-browser entries (and repair stale ProgIDs, as `--register` does) | `winreg.Register` + `winreg.RepairStaleDefaults` (§3.1, §3.4) |
| 2 | Enable start-at-login | `winreg.SetAutostart` (§7) |
| 3 | Spawn the tray detached, unless one is already running | `exec` + `tray.IsRunning` (§16.2) |
| 4 | Open the Default Apps deep link if registration succeeded | `winutil.ShellOpen("ms-settings:defaultapps")` — the same URI the tray's fix-default item uses (§3.3) |
| 5 | Notify the user of the one remaining manual step | `notify.Info` (§10) |

Step 1 calls the **existing** register routine — it never duplicates registry writes. Step 5 names only the manual step Windows reserves for the user (e.g. *"Guise is registered and running. Last step: in the Settings window that just opened, pick Guise and choose Set default."*); when guise is already the default it says so and names nothing. Detecting whether the user actually sets the default is the tray's existing job (its live §3.5 status item) — `--setup` does not block or poll.

The orchestration lives in **`internal/setup`** as a pure function whose side effects (register, autostart, tray-spawn, deep-link, notify) are injected as a `Deps` struct. This keeps step order, idempotency, and fail-soft behavior unit-testable cross-platform with fakes; `main_windows.go` wires the real Win32 implementations. Non-Windows builds never reach it (the whole binary is the `main_other.go` stub, like every other mode).

### 16.2 Single-instance tray (idempotency)

`--setup` must result in **exactly one** running tray, even on a re-run. The tray (§6) is therefore single-instance: `Run` acquires a per-session named mutex (`Local\GuiseTraySingleton`) and exits immediately if another instance already holds it. `--setup` checks `tray.IsRunning` first to avoid a redundant spawn, but the mutex guard is the real backstop — a tray that starts between the check and the spawn simply self-exits, so the race is harmless. The mutex is `Local\`-scoped to the login session, matching guise's per-user model.

### 16.3 Deep-link fallback

Step 4 fails soft through a chain: the `ms-settings:defaultapps` deep link, falling back to reciting the manual click-path (`Settings → Apps → Default apps → Guise → Set default`) in step 5's message if the shell open fails. The user is never stranded without knowing where to go.

### 16.4 Failure handling & logging

Every step's outcome is logged to `guise.log` (§9) in the one-line-per-event style, so a failed setup is fully reconstructable from the log. Any single step failing is logged, surfaced to the user, and continues where it makes sense (if registration fails, setup still enables autostart and starts the tray, but skips Default Apps because Guise may be missing from the list). `--setup` always exits 0 — it is best-effort onboarding, not a gate.

### 16.5 Opening guise.exe with no arguments

Someone who downloads `guise.exe` will double-click it. That is not a link click: the registered command is `"<exe>" "%1"` (§3.1), so Windows always passes an argument, even an empty one. A bare launch therefore does the following (`setup.Launch`):

- **Not registered** (no `GuiseHTML` command, or its exe is gone): ask Yes/No before doing anything, naming the exe's current location, because setup records that path. **Yes** runs `--setup`; **No** changes nothing.
- **Registered:** start the tray if it isn't running, then say it is in the system tray and where Windows hides icons. The tray is started from the *registered* exe, so opening a stray download never moves an existing install.
