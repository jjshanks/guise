---
title: guise
type: docs
---

<p align="center">
  <img src="logo.png" alt="guise" width="180">
</p>

# guise

**Route every clicked link to the right Chrome profile — automatically.**

`guise` is a tiny Windows 11 app that registers itself as your default web
browser. When you click a link anywhere in Windows, it matches the URL against
an ordered list of regex rules and launches Chrome with the **profile bound to
the first matching rule**. No match → plain Chrome, exactly as before.

```text
chrome.exe --profile-directory="Profile 3" https://github.com/foo
```

One binary, three modes, a system-tray rule editor — and it writes only to
`HKEY_CURRENT_USER`, so it never needs admin rights.

## Why

If you keep separate Chrome profiles for work, personal, and a side project,
you know the dance: click a link, land in the wrong profile, copy the URL, paste
it into the right window. `guise` skips all of that.

## Highlights

- **Regex routing** — ordered rules, first match wins, full RE2 syntax.
- **Per-profile** — bind any rule to any Chrome profile you have.
- **Source app** — match on the app the link came from, such as Slack, alone or
  together with a URL pattern.
- **Incognito** — open a rule's links in an incognito window.
- **URL rewrites** — find and replace text in a URL before it opens, e.g.
  `x.com` → `xcancel.com`.
- **No elevation** — HKCU only; no UAC prompt, no admin install.
- **Fails open** — bad config or a vanished profile never breaks a click; it
  just falls back to launching Chrome normally.
- **Tray editor** — add, reorder and test rules from a system-tray UI.
- **Default-browser watchdog** — the tray warns you if Windows switches your
  default browser away from guise.
- **Updates** — the tray checks GitHub Releases, verifies the download and
  installs it when you confirm. winget installs update through winget instead.

## Get started

Install with winget:

```powershell
winget install jjshanks.guise
```

Then finish setup once:

1. Run `guise --register` to register guise as a browser.
2. Run `guise --tray`, then turn on **Start at login** in the tray menu.
3. Choose guise in **Settings → Apps → Default apps → Guise → Set default**.
   Windows 11 doesn't let apps do this for you.

To add rules, choose **Edit rules…** in the tray menu. To update later, run
`winget upgrade jjshanks.guise`.

**Without winget:** download `guise.exe`, move it to
`%LOCALAPPDATA%\Programs\Guise\`, and follow the same steps from that folder,
running `.\guise.exe` in place of `guise`.

{{< button href="https://github.com/jjshanks/guise/releases/latest" >}}Download the latest release{{< /button >}}

See the [**documentation**]({{< relref "docs" >}}) for more, or browse the source
on [GitHub](https://github.com/jjshanks/guise).
