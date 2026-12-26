<p align="center"><img src="docs/icon.png" width="128" alt="Log Unico icon"></p>

# Log Unico — one ADIF log from all your ham radio logs (macOS and Windows)

▶️ **Video:** [Log Unico on YouTube](https://youtu.be/6mtiPuiszY0)

**Reads your logs from MacLoggerDX (Mac) or Log4OM 2 (Windows), WSJT-X, UDP, ADIF files, QRZ.com, LoTW and eQSL, merges them into a single ADI file without duplicates, and sends each log the QSOs it is missing.**

✨ **Made with AI Claude by IU6CWS** · 🇬🇧 🇮🇹 English and Italian interface ([istruzioni in italiano](LEGGIMI.md))

![Log Unico with demo QSOs](docs/screenshot.png)

*Screenshot with demo data.*

## Features

- **One final log** – `Documents/Log Unico/LogUnico.adi`, updated by itself while the app is open, with one backup kept for each day.
- **See what is missing where** – coloured tags on every QSO show which logs have it and which don't.
- **Sync** – reads everything again, updates the final log and asks where to add the missing QSOs. Nothing is sent to other logs without your confirmation.
- **Try with one** – send a single QSO first, or just save the missing ones to a file.
- **Smart merging** – same callsign, band and compatible mode within 5 minutes (adjustable) is the same QSO; other sources only fill in empty fields.
- **Protected passwords** – in the macOS Keychain, or encrypted for your Windows user (DPAPI).
- **Automatic updates** – it tells you when a new version is out and installs it with one click (or by itself, if you choose so).
- **English and Italian** – the app follows the language of your computer; change it in *Settings › Language*.
- **☕ Buy me a Coffee** button (Ko-fi).

## Sources and destinations

| Log | Reads | Adds missing QSOs | Completes missing data |
|---|---|---|---|
| MacLoggerDX (Mac) | Its database | Yes: if the program is closed, the app opens it | Yes, with the program closed: empty fields only, after a backup |
| Log4OM 2 (Windows) | Its SQLite database, found automatically | Yes, over UDP: if the program is closed, the app opens it | Yes, with the program closed: empty fields only, after a backup |
| WSJT-X, JTDX, Aurora and other `.adi` files | Yes | Yes | Yes, after a backup |
| UDP (WSJT-X, JTDX, N1MM, ADIF) | Multicast 224.0.0.1:2237 or a direct port | Sends the listed QSOs | – |
| QRZ.com Logbook | API key (subscription needed) | Yes | Only for QSOs not yet confirmed |
| LoTW | User and password | Yes, signed with TQSL | No: LoTW does not allow it |
| eQSL | User and password | No, read only | No |

> **Before the first sync, make a copy of your logs.** A QSO uploaded to LoTW cannot be deleted.

## Download

From the [Releases](../../releases) page.

### Windows 10 / 11 (64-bit)

Download `LogUnico-1.8.0-Windows-x64.zip`, unzip it and open **Log Unico.exe**. There is nothing to install: the window uses Microsoft Edge (or Chrome).

The program is not signed. If SmartScreen stops it, choose *More info → Run anyway*. When the firewall asks, allow private networks, otherwise UDP cannot receive QSOs. LoTW uploads need [TQSL](https://lotw.arrl.org/lotw-help/installation/).

### macOS 13+ (Apple Silicon)

Download `LogUnico-1.8.0-macOS-arm64.zip`, unzip it and drag **Log Unico.app** to Applications.

The app is not notarized. If macOS blocks it the first time, open *System Settings → Privacy & Security* and choose *Open Anyway*. Then allow access to the Documents folder, to the local network (for UDP) and to MacLoggerDX when asked.

## Log4OM 2 (Windows)

On Windows, Log4OM 2 takes the place of MacLoggerDX.

- **Read**: the app finds the SQLite database used by Log4OM and opens it read-only. If it is not found, enter its path in *Settings*. MySQL databases are not supported: export an ADIF file instead.
- **Missing QSOs** are sent to Log4OM over UDP. In Log4OM open *Settings > Program Configuration > Software integration > Connections* and add a *UDP INBOUND* connection of type *ADIF_MESSAGE* on port 2235 (the port can be changed in both programs). If Log4OM is closed, the app opens it and waits until it is listening. After the first QSO, and then every 20, the app checks that it really reached the log.
- **Missing data** (locator, name, reports, LoTW and eQSL confirmations) is added only to empty fields, with Log4OM closed and after a backup of the database.

## Updates

Once a day the app asks GitHub for the latest release of this repository. **Update** downloads it, checks its SHA-256 against the one published by GitHub, replaces the app and reopens it. The previous version is kept in the `aggiornamento/precedente` folder of the app data. Nothing is installed during an upload. You can turn the check off in *Settings*.

Versions up to 1.4.0 have no updater: install 1.5.0 by hand once.

## Build from source

### macOS

You need the Apple Command Line Tools (`xcode-select --install`) and [Go](https://go.dev/dl/) (version in `engine/go.mod`).

```bash
git clone https://github.com/iu6cws/Log-Unico.git
cd Log-Unico
bash compila.sh          # builds the engine if missing, then the app in build/
bash compila.sh motore   # runs the tests and rebuilds the engine too
```

### Windows

On any system with Go and `bash` (on Windows, Git Bash):

```bash
bash compila-windows.sh   # creates build/LogUnico-<version>-Windows-x64.zip
```

## Project structure

| Path | Content |
|---|---|
| `Sorgenti/main.swift` | Native macOS window and menus |
| `engine/` | The engine in Go: readers, merging, sync, sending, tests |
| `engine/platform_unix.go`, `engine/platform_windows.go` | The parts that differ between macOS and Windows |
| `engine/web/index.html` | The interface |
| `Risorse/` | Icon and bundle info |

The engine listens only on `127.0.0.1`, with a random key created at every start.

## Author

Damian, **IU6CWS**. 73!

- 🌐 QRZ.com: [qrz.com/db/IU6CWS](https://www.qrz.com/db/IU6CWS)
- ▶️ YouTube: [Radio Station IU6CWS](https://www.youtube.com/@RadioStationIU6CWS)
- 💻 GitHub: [github.com/iu6cws](https://github.com/iu6cws)

## License

PolyForm Noncommercial 1.0.0 – free for personal, amateur radio and other non-commercial use; commercial use only with the author's written permission. See [LICENSE](LICENSE) and [NOTICE.md](NOTICE.md).

## Support

If you find this software useful, you can support its development with a voluntary tip (no goods or services are provided in exchange):

[![Support IU6CWS on Ko-fi](https://img.shields.io/badge/Ko--fi-Support%20IU6CWS-FF5E5B?logo=ko-fi&logoColor=white)](https://ko-fi.com/iu6cws)
