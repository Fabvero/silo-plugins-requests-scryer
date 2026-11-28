# Scryer Requests plugin for Silo

A [Silo](https://siloserver.org) `request_router.v1` plugin that sends Silo's movie, series and anime
requests to [Scryer](https://www.scryer.media), on the same model as the
[Seerr](https://github.com/Silo-Community/silo-plugins-requests-seerr) and
[Sonarr/Radarr](https://github.com/Silo-Community/silo-plugins-requests-arr) plugins.

## What it does

| Silo RPC | Scryer (GraphQL, `POST <base>/graphql`, `Authorization: Bearer <key>`) |
|---|---|
| `Fulfill`, mode **Add directly** (default) | `addTitle` (monitored, library and quality profile you chose; Scryer reuses a title already in the library), `setTitleMonitored` if a reused title was unmonitored, then `triggerAcquisitionSearch` |
| `Fulfill`, mode **Scryer request** | `submitMediaRequest` in Scryer's request queue, then `approveMediaRequest` when **Auto-approve** is on |
| `CheckStatus` | `title(id)`: media files / owned episodes → `completed`; the title's download queue → `downloading` with progress (bytes, ETA, phase); otherwise `queued`. A pending request stays `queued`; a rejected, cancelled or deleted one is `failed` |
| `TestConnection` | `me` + `scryerVersion`, then checks the configured libraries and quality profiles |
| `ListConfigOptions` | `libraries` and `qualityProfileSettings`, to fill the selects |
| `Validate` | Same checks at save time; an unreachable Scryer does not block the save |

Identification uses the TMDB, TVDB and IMDb ids Silo sends (at least one is required). Series flagged as anime
go to Scryer's **ANIME** facet when **Anime routing** is on and an anime library exists.

Each status also carries requester-facing wording (SDK `RequestStatusWording`): *Not out yet* with the
expected date for a movie Scryer is waiting on, *Searching*, *Not monitored*, *Partly available*,
*Needs attention* or *Awaiting approval*. The raw status (`not_released`, `wanted`, `partial`, …) is in
`external_status`. Note: Silo builds up to `0a631fb9` (Nov 2026) declare SDK v0.35 but do not read plugin
wording yet; until they do, only admins see the raw status and message.

Target external ids are `title:<scryer title id>` or, while a request awaits approval, `request:<scryer request id>`.

### Limits

- Whole series only (`supports_seasons: false`), as in the Seerr plugin. The episodes to monitor are set by **Episodes to monitor**.
- Scryer keeps one title per library. For HD **and** 4K, create two connections to the same Scryer: one normal,
  one with **This connection handles 4K requests** on, 4K quality profiles and ideally separate libraries.
  A 4K connection takes only 2160p qualities; any other connection takes only non-4K ones.
- In request mode, requests are attributed to the API key's owner.

## Configuration in Silo

1. Admin > Integrations > Plugins > Catalog > **Install from a file**: upload `dist/plugin-linux-amd64`
   (or the build for your server's OS and processor). The plugin is listed as **Unverified**.
2. Add a **Scryer** connection: base URL (`https://scryer.example.com`; the scheme defaults to https and a
   trailing `/graphql` is accepted) and a Scryer API key (Scryer: your account > API keys).
3. Choose the mode, then optionally the libraries and quality profiles, then **Test connection**.

### Routing to several libraries (Silo advanced routing)

The library and quality profile selects can be overridden per Silo route. Example, original-language films
to one library and French films to another: switch Silo's request routing to **Advanced**, then add a route
with the condition *original language = fr* whose destination is the Scryer server with **Movie library**
overridden to the French library, and a catch-all route below it that keeps the default (VO) library.
Routes can also match genres, keywords, countries, years, networks, studios, requesters, series status,
content rating and anime.

Silo's routing sets `is_4k` itself for each tier it sends, so one Scryer server can serve both tiers.

## Installing from this repository (updates without re-uploading)

This repository is also a Silo plugin repository. Its index, `catalog/manifest.json` on `main`, lists the
latest release with the URL and SHA-256 of each binary.

1. In Silo: Admin > Integrations > Plugins > add a plugin repository with the URL
   `https://raw.githubusercontent.com/Fabvero/silo-plugins-requests-scryer/main/catalog/manifest.json`.
2. Install **Scryer Requests** from the catalog. Silo then checks this repository for new versions
   (on startup and when the catalog is refreshed) and offers or applies them.

Releases are not signed, so Silo lists the plugin as unsigned, the same as an uploaded file.

## Release

1. Set `version` in `manifest.json` (for example `0.3.0`) and commit it to `main`.
2. Tag that commit and push the tag:

   ```sh
   git tag v0.3.0 && git push origin main v0.3.0
   ```

[`release.yml`](.github/workflows/release.yml) refuses a tag that does not match `manifest.json` or is not on
`main`. Otherwise it runs the tests, builds `plugin-<os>-<arch>` for every platform, publishes the GitHub release
with `checksums.txt`, and commits the new `catalog/manifest.json` to `main`.

After renaming a config key, re-save the Scryer server in Silo (Admin > Requests > Settings): updating the plugin
does not rewrite the saved config.

## Development

Requires Go ≥ 1.26.3 (or Docker: `docker run --rm -v $PWD:/src -w /src golang:1.26 make test build-all`).

```sh
make test        # unit tests (Scryer stubbed)
make build-all   # dist/plugin-<os>-<arch>
SCRYER_URL=https://scryer.example.com SCRYER_API_KEY=... make test-live   # read-only check against a real Scryer
```

The live test runs only queries; mutations are sent without variables so Scryer validates them against its schema
and rejects them before running anything.

License: AGPL-3.0-only.
