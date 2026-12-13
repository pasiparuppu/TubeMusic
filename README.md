<div align="center">

<img src="./resources/icon.png" alt="TubeMusic" width="72" height="72">

<h1>TubeMusic</h1>

<p align="center">
  <a href="https://github.com/pasiparuppu/TubeMusic/releases/latest">Releases</a>
  ·
  <a href="#installation">Installation</a>
  ·
  <a href="#features">Features</a>
  ·
  <a href="https://github.com/pasiparuppu/TubeMusic/issues">Issues</a>
</p>

[![Build](https://img.shields.io/github/actions/workflow/status/pasiparuppu/TubeMusic/test.yml?style=flat-square&label=build)](https://github.com/pasiparuppu/TubeMusic/actions/workflows/test.yml)
[![Release](https://img.shields.io/github/v/release/pasiparuppu/TubeMusic?style=flat-square&label=release&color=blue)](https://github.com/pasiparuppu/TubeMusic/releases/latest)
[![License](https://img.shields.io/github/license/pasiparuppu/TubeMusic?style=flat-square&label=license)](./LICENSE)
[![Downloads](https://img.shields.io/github/downloads/pasiparuppu/TubeMusic/total?style=flat-square&label=downloads&color=informational)](https://github.com/pasiparuppu/TubeMusic/releases)

### A native, familiar music streaming client

Stream from your favorite services, your own media servers, and play local files — all in one **native** desktop app.

<p align="center">
  <a href="https://github.com/pasiparuppu/TubeMusic/releases/latest">
    <img src="https://img.shields.io/badge/Download_for_macOS-000000?style=for-the-badge&logo=apple&logoColor=white" alt="Download for macOS" />
  </a>
  <a href="https://github.com/pasiparuppu/TubeMusic/releases/latest">
    <img src="https://img.shields.io/badge/Download_for_Windows-0078D6?style=for-the-badge&logo=windows11&logoColor=white" alt="Download for Windows" />
  </a>
  <a href="https://github.com/pasiparuppu/TubeMusic/releases/latest">
    <img src="https://img.shields.io/badge/Download_for_Linux-FCC624?style=for-the-badge&logo=linux&logoColor=black" alt="Download for Linux" />
  </a>
</p>

</div>

> [!IMPORTANT]
> **TubeMusic is not a piracy tool.**
>
> TubeMusic is not a platform for obtaining or sharing copyrighted material. We will not implement any functions that can be used to export decrypted streams, DRM licenses, content keys, or to convert protected streams into media files.
>
> TubeMusic is not designed to circumvent subscriptions or other restrictions put in place by music streaming platforms. If the service demands that you have a valid subscription in order to play back their tracks, so will TubeMusic.
>
> Features aimed at ripping, downloading, distributing, or gaining access to protected streaming content are out of scope for the project.

## Features

- **Streaming services** — YouTube Music built in, plus Spotify, Apple Music, Deezer, Tidal, and SoundCloud ready to enable in **Settings › General**
- **Personal media servers** — Connect your Jellyfin, Plex, or Subsonic / OpenSubsonic (Navidrome, Gonic, Airsonic…) library
- **Local music** — Play MP3, FLAC, Ogg Vorbis, WAV, ALAC, and AAC files with artwork and `.lrc` lyrics
- **Now Playing** — Synced lyrics with animated stage styles, cover wall, queue editing, shuffle, repeat, and AutoPlay radio
- **Native desktop feel** — Fast, lightweight, no WebView; macOS notch player, system tray, and media key controls
- **Audio controls** — Equalizer, smooth fades on pause and seek, loudness normalization, and session restore
- **Podcasts & captions** — Live on-device podcast captions as episodes play
- **Plugins** — Extend TubeMusic with community plugins directly from the sidebar

## Installation

### macOS

<p>
  <a href="https://github.com/pasiparuppu/TubeMusic/releases/latest">
    <img src="https://img.shields.io/badge/macOS_(.dmg)-Apple_Silicon_%26_Intel-000000?style=for-the-badge&logo=apple&logoColor=white" alt="Download macOS Disk Image" />
  </a>
</p>

Download the latest `.dmg` for **Apple Silicon (`arm64`)** or **Intel (`amd64`)** from [Releases](https://github.com/pasiparuppu/TubeMusic/releases/latest) and drag TubeMusic into your Applications folder.

### Windows

<p>
  <a href="https://github.com/pasiparuppu/TubeMusic/releases/latest">
    <img src="https://img.shields.io/badge/Windows_(.exe)-x64_%26_ARM64-0078D6?style=for-the-badge&logo=windows11&logoColor=white" alt="Download Windows Installer" />
  </a>
</p>

Download and run the latest `tubemusic-setup-*-amd64.exe` (or `arm64.exe` on Windows on ARM) from [Releases](https://github.com/pasiparuppu/TubeMusic/releases/latest).

### Linux

<p>
  <a href="https://github.com/pasiparuppu/TubeMusic/releases/latest">
    <img src="https://img.shields.io/badge/Linux_(.deb)-Debian_%2F_Ubuntu-A81D33?style=for-the-badge&logo=debian&logoColor=white" alt="Download Debian Package" />
  </a>
  <a href="https://github.com/pasiparuppu/TubeMusic/releases/latest">
    <img src="https://img.shields.io/badge/Linux_(.tar.gz)-Portable_Archive-FCC624?style=for-the-badge&logo=linux&logoColor=black" alt="Download Linux Tarball" />
  </a>
</p>

Download the `.deb` package or portable `.tar.gz` archive for **x64 (`amd64`)** or **ARM64 (`arm64`)** from [Releases](https://github.com/pasiparuppu/TubeMusic/releases/latest).

## Languages

| Language | Code |
| --- | --- |
| English | `en` |
| 简体中文 | `zh-CN` |

## Star History

<a href="https://www.star-history.com/?repos=pasiparuppu%2FTubeMusic&type=date&logscale=&legend=top-left">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="https://api.star-history.com/chart?repos=pasiparuppu/TubeMusic&type=date&theme=dark&legend=top-left" />
    <source media="(prefers-color-scheme: light)" srcset="https://api.star-history.com/chart?repos=pasiparuppu/TubeMusic&type=date&legend=top-left" />
    <img alt="Star History Chart" src="https://api.star-history.com/chart?repos=pasiparuppu/TubeMusic&type=date&legend=top-left" />
  </picture>
</a>

## Credits

TubeMusic is built with and inspired by some incredible open-source projects:

- [Sonora](https://github.com/sonorahq/sonora) — reference and inspiration for multi-service streaming support
- [MyGo](https://github.com/egoist/mygo) — native desktop UI framework
- [MyGo Music](https://github.com/egoist/mygo-music) — the music player TubeMusic is built on
- [BitChord](https://github.com/kushagrasinghx/BitChord) — the YouTube Music client TubeMusic grew from
- [folia-major](https://github.com/chthollyphile/folia-major) — lyric stage animations

## License

TubeMusic is free software, released under the [GNU Affero General Public License v3.0](LICENSE).

TubeMusic is an independent, unofficial client and is not affiliated with, endorsed, or supported by Google, YouTube, Spotify, Apple, Deezer, Tidal, SoundCloud, Jellyfin, or Plex.
