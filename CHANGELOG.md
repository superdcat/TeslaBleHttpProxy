# Changelog

All notable changes are listed here. `Unreleased` is what `main` and the Docker image `:edge` contain; each version heading matches a release tag and the Docker image `:<version>` (the newest one is also `:latest`).

## Unreleased

## 2.5.0-tb.4 - 2026-12-18

`2.5.0-tb.1`, `2.5.0-tb.2` and `2.5.0-tb.3` were tagged but not published (release notes missing for the first two, a test too slow on Linux for the third): everything below, and the section `2.5.0-tb.1`, is first published in `2.5.0-tb.4`.

### Compatibility note

- A `GET` of `vehicle_data?wakeup=true` that a browser sends from another website is now refused with `403`, like a cross-site `POST` (same answer: `cross-origin request detected ...`), because the request wakes the vehicle. evcc, the Jeedom plugin, curl and Home Assistant send neither `Origin` nor `Sec-Fetch-Site` and are not affected; neither is a page whose origin is listed in `trustedOrigins`. The check **reduces** the risk and does not close it: a browser sends `Sec-Fetch-Site` only to an HTTPS or `localhost` address, and no `Origin` on a `no-cors` request (an image, a navigation). On a proxy reached over plain HTTP on the local network (`http://<IP of the LAN>`), only a CORS `fetch` (which carries `Origin`) is therefore refused, and a web page can still wake the vehicle with a `no-cors` request. DNS rebinding also gets past the protection of the `POST` requests, because `Origin` then equals `Host`. Only an `apiToken` really protects the proxy.
- With `wait=false`, a `command` for a VIN that is not valid is now refused at once with `503` (`Vehicle is not in range: invalid VIN (...)`). Before, it was answered `200` and failed in the background. The same VIN with `wait=true` was already answered `503` after a scan.

### Hardening

- Simultaneous requests of the same kind (same route, same VIN) share one read, and the two routes `body_controller_state` and `connection_status` share the single place in the BLE queue: one read at most is in the BLE queue (all VINs together), and a new read is refused at once with `command queue is full, the vehicle is not reachable at the moment` when two are already waiting. A command no longer waits behind a burst of reads, and reads abandoned by their clients are not sent. A large request body (over 1024 bytes once decoded) is summarized in the in-memory log (`/api/logs`) instead of being kept whole; a normal body stays a JSON object.
- A VIN that is not 17 characters of digits and capital letters (no I, O, Q) is refused before any scan or queue: `503` `Vehicle is not in range: invalid VIN (3 characters instead of 17)` on `body_controller_state`, `vehicle_data` and `command`; a vehicle not seen (`200`, `rssi` `null`) on `connection_status`; a message on the `send_key` form. The VIN is no longer repeated in a `reason` nor written to the logs.
- Text taken from the URL (command, endpoint) is shortened to 64 characters in a `reason` and in the logs, non-printable characters are replaced by `?`.
- The body of a `command` is limited to 64 KiB (`invalid request body: larger than 65536 bytes`); a body that could not be read in full is refused (`invalid request body: could not be read`) instead of being executed; every other request body is limited the same way.
- HTTP server delays: headers within 10 seconds, request within 30 seconds, keep-alive closed after 120 seconds. No limit on the answer of the vehicle routes, so `wait=true` commands are not cut.
- The pages (`/`, `/dashboard`, `/logs`, `/api/logs`, `/api/logs/stats`, `/static/`, `/api/proxy/1/version`, `/api/proxy/1/capabilities`, `/api/proxy/1/status`) must be read within 30 seconds: a client that stops reading a large answer is disconnected. The vehicle routes and the forms have no such limit.
- Request headers are limited to 64 KiB: a larger request is answered `431` before any handler.
- The dashboard refresh (`/api/proxy/1/status/refresh`) gives up after 90 seconds, the longest wait the proxy admits for a command: it answers `503` `context deadline exceeded`, and the queue skips the read.
- A request whose body never arrives in full (a `Content-Length` that lies) is closed after the read delay instead of keeping its connection.
- A form of `/gen_keys` or `/remove_keys` that cannot be read in full (body cut short, a `Content-Length` that lies, a body over 64 KiB, a malformed `Content-Type` or a badly encoded URL) generates or removes no key: the dashboard shows an error. Before, a truncated form fell back on the default role, or on the role of the URL.
- A panic in the processing of a read shared by the proxy (`body_controller_state`, `connection_status`; not in the Bluetooth loop) is caught and logged: every client waiting for it gets `503` `internal error of the proxy during the read, please retry`, and the proxy keeps serving.
- The CI runs the tests with the race detector (job `race`).

## 2.5.0-tb.1 - 2026-12-15

### From wimaha 2.4.0 and 2.5.0

This release merges wimaha/TeslaBleHttpProxy 2.5.0 into the fork. Everything listed under 2.5.0 and 2.4.0 below is in it: status dashboard and `status` routes, cross-origin protection and `trustedOrigins`, strict error reporting, `body_controller_state` through the command queue, `releaseAdapterWhenIdle`, `connectionTimeout`, the updated BLE library, Go 1.27 and the simulated vehicle in the tests. The fork keeps its own features (below) on top of it.

### Differences from wimaha 2.5.0

- `connectionTimeout` accepts 10 to 120 seconds (wimaha: any positive value). An invalid value is replaced by 29 with a warning.
- A BLE connection used only for `body_controller_state` or `connection_status` (no command) is tried once and closed at once, so the reading of an out-of-range vehicle ends quickly.
- The status routes `/api/proxy/1/status` and `/api/proxy/1/status/refresh` use the same token as the dashboard: with an `apiToken` set they take HTTP Basic (any user name, the token as password), not a Bearer token, like `/api/logs`. Without a token nothing changes.
- `/gen_keys` and `/remove_keys` take `POST` only, as in wimaha 2.5.0, with the role read from the form (`role=owner` or `role=charging_manager`). This is the only exception to "no existing route changes" and follows wimaha. Scripts that used `GET` must switch to `POST`.
- `proxy_routes` of `/api/proxy/1/capabilities` lists `refresh` and `status` next to `capabilities`, `connection_status` and `version`.
- New `reason` texts: `command queue is full, the vehicle is not reachable at the moment` when the queue is full (the request is answered at once, as in wimaha 2.5.0), and `BLE control was restarted (active key changed), please retry` when a key change replaced the command loop.
- `releaseAdapterWhenIdle` follows wimaha 2.5.0: the command loop hands the adapter back before each wait, as soon as the connection is closed. The fork's former hold window of 2.3.0-tb.x is gone, so the adapter is given back `connectionTimeout` seconds after the connection opened (behaviour change for setups that used it). The names `connectionTimeout` and `releaseAdapterWhenIdle` are the same as in wimaha, so no priority between names applies; only the parsing of `connectionTimeout` differs (10 to 120 seconds).
- Fork validation differs from wimaha 2.5.0 in a few places (the fork registry of Fleet commands replaces the wimaha parsers; the bodies sent by energy-brain are all accepted): a text value with spaces around an integer is refused for integer arguments (`set_charging_amps " 16 "`, `set_charge_limit`), where wimaha accepts it; `enabled` is required on `add_charge_schedule`; the `days_of_week` mask must be 1 to 127 (wimaha accepts 0); numbers written as text are accepted for `id`, `lat` and `lon`.
- The pull request test images (`:pr-<number>`) and the `:dev` image of wimaha are not built; the fork publishes `:edge` (build of `main`), `:latest` and `:<version>`.

### Fork features since 2.3.0-tb.1

- Complementary commands: `charge_max_range`, `charge_standard`, `schedule_software_update`, `cancel_software_update`, `adjust_volume`, `media_toggle_playback`, `add_precondition_schedule`, `remove_precondition_schedule`, `set_scheduled_departure`.
- Climate, seats and steering wheel commands, `window_control`, `set_scheduled_charging`, charge schedule commands with the same bodies as the official Tesla proxy.
- Vehicle data endpoints: `drive_state`, `closures_state`, `tire_pressure`, `software_update`, `location_data`, `charge_schedule_data`, `preconditioning_schedule_data`.
- `connection_status` route: BLE presence by scan, no wake-up.
- `btAdapter`: choose the Bluetooth adapter.
- Optional `apiToken` (Bearer on the API, Basic on pages and `/api/logs`), `GET /api/proxy/1/capabilities`, strict body validation before queuing, requests abandoned by their client no longer sent to the vehicle.

## 2.5.0 - 2026-10-19

### Upgrade notes

Normal setups with evcc or Home Assistant are not affected and need no changes. The points below only matter in the cases they name.

- If you open the dashboard through a reverse proxy over plain HTTP that rewrites the `Host` header, its buttons now answer `403`. Set [`trustedOrigins`](docs/environment_variables.md#trustedorigins) to the address you open in the browser. Over HTTPS nothing needs to be set. ([#170](https://github.com/wimaha/TeslaBleHttpProxy/pull/170))
- `/gen_keys` and `/remove_keys` accept `POST` only. `GET` now returns `405`. The dashboard already uses `POST`; only scripts or bookmarks that called these undocumented endpoints with `GET` must switch. ([#170](https://github.com/wimaha/TeslaBleHttpProxy/pull/170))
- Requests that fail are now always reported as failures (`result: false`, HTTP 503). Before, some of them, for example `set_charging_amps` without a body, returned `result: true` without doing anything. Commands sent without `wait=true` that cannot be queued (queue full, key change) now return 503 instead of "will be processed shortly". `body_controller_state` waits in the command queue and answers with an error after 15 seconds if the proxy is busy, for example retrying while the car is out of range. ([#174](https://github.com/wimaha/TeslaBleHttpProxy/pull/174))

### Security

- State-changing requests a browser sends from another website are rejected with `403`, so a page you visit can no longer change your keys or send commands to the car. evcc, curl and Home Assistant send neither `Origin` nor `Sec-Fetch-Site` and are not affected. ([#170](https://github.com/wimaha/TeslaBleHttpProxy/pull/170))
- Dashboard and log viewer escape all output (`html/template`). ([#170](https://github.com/wimaha/TeslaBleHttpProxy/pull/170))

### Added

- Vehicle status on the dashboard: connection and sleep state, battery and charging, climate, lock state, last contact and last error per vehicle, each with the time its data is from. It updates itself every 10 seconds from what the proxy already knows and never contacts the vehicle on its own; **Refresh** fetches current data without waking it, **Wake & refresh** wakes it first. New endpoints `GET /api/proxy/1/status` and `POST /api/proxy/1/status/refresh`. ([#168](https://github.com/wimaha/TeslaBleHttpProxy/issues/168), [#176](https://github.com/wimaha/TeslaBleHttpProxy/pull/176))
- `trustedOrigins` environment variable for reverse proxies over plain HTTP that rewrite the `Host` header, and for web pages on other origins that call the API. See [environment variables](docs/environment_variables.md#trustedorigins). ([#170](https://github.com/wimaha/TeslaBleHttpProxy/pull/170))
- Docker image `:dev`, built from `main` on every push. ([#171](https://github.com/wimaha/TeslaBleHttpProxy/pull/171))
- Docker image `:pr-<number>` for every pull request from a branch of this repository, to test a change on a car before it is merged. See Test images for pull requests (not built by the fork, see Differences). ([#175](https://github.com/wimaha/TeslaBleHttpProxy/pull/175))
- `releaseAdapterWhenIdle` environment variable: hands the Bluetooth adapter back to the system between connections, so other Bluetooth services on the same host can use it. Off by default. Fixes [#158](https://github.com/wimaha/TeslaBleHttpProxy/issues/158), based on [#161](https://github.com/wimaha/TeslaBleHttpProxy/pull/161) by @AloisKlingler. ([#174](https://github.com/wimaha/TeslaBleHttpProxy/pull/174))
- `connectionTimeout` environment variable: how long a connection stays open after a command (default 29 seconds as before). Based on [#161](https://github.com/wimaha/TeslaBleHttpProxy/pull/161) by @AloisKlingler. ([#174](https://github.com/wimaha/TeslaBleHttpProxy/pull/174))
- README examples for `set_charge_limit` and `set_sentry_mode`. ([#169](https://github.com/wimaha/TeslaBleHttpProxy/pull/169))

### Fixed

- `set_charging_amps`, `set_charge_limit` and `set_sentry_mode` with a missing or invalid body answer with an error before the car is contacted. Before, they could report success without doing anything. Other errors that are not retried are reported too instead of coming back as success. ([#174](https://github.com/wimaha/TeslaBleHttpProxy/pull/174))
- `body_controller_state` goes through the command queue: it no longer opens a second Bluetooth connection next to a running command, and it is answered right away on an open connection. ([#174](https://github.com/wimaha/TeslaBleHttpProxy/pull/174))
- Changing or generating keys in the dashboard stops the previous command loop instead of leaving it running next to the new one. Requests during the change get a clear error instead of hanging. ([#174](https://github.com/wimaha/TeslaBleHttpProxy/pull/174))
- A client that disconnects while a response is written no longer stops the proxy. ([#170](https://github.com/wimaha/TeslaBleHttpProxy/pull/170))

### Changed

- `body_controller_state` waits in the command queue like every other request. If the proxy is busy with another command or retrying a connection, it answers with an error after at most 15 seconds instead of opening a second connection. A caller that gave up is not sent to the vehicle later. ([#174](https://github.com/wimaha/TeslaBleHttpProxy/pull/174))
- Errors are reported more strictly: requests that failed without being retried (for example a missing body) now return `result: false` (HTTP 503), where some used to return `result: true`. ([#174](https://github.com/wimaha/TeslaBleHttpProxy/pull/174))
- When the command queue is full (50 waiting requests, the vehicle has been unreachable for a while), new requests are answered with an error right away instead of waiting. ([#174](https://github.com/wimaha/TeslaBleHttpProxy/pull/174))
- Sending a key to the vehicle from the dashboard closes an idle connection of the command loop first and waits at most 30 seconds for a busy one. ([#174](https://github.com/wimaha/TeslaBleHttpProxy/pull/174))
- Updated BLE library ([wimaha/ble_BleConnectFix#1](https://github.com/wimaha/ble_BleConnectFix/pull/1)): when the proxy closes the adapter, it is brought back up, so BlueZ sees it again. Needed for `releaseAdapterWhenIdle`. ([#174](https://github.com/wimaha/TeslaBleHttpProxy/pull/174))
- Building from source requires Go 1.27 or newer; the Docker image is built with Go 1.27.2. ([#172](https://github.com/wimaha/TeslaBleHttpProxy/pull/172), [#178](https://github.com/wimaha/TeslaBleHttpProxy/pull/178))
- Tests run against a simulated vehicle, so commands, connection handling and the HTTP API are covered without a car. ([#169](https://github.com/wimaha/TeslaBleHttpProxy/pull/169))

## 2.4.0 - 2026-10-17

Changes up to and including 2.4.0 are described in the [GitHub releases](https://github.com/wimaha/TeslaBleHttpProxy/releases).

## Releasing

Before you push a release tag (the fork tags are `X.Y.Z-tb.N`):

1. Rename `## Unreleased` to `## <version> - <date>` and add a new, empty `## Unreleased` above it.
2. In README and `docs/`, replace every marker line `*(unreleased)*` with `*(since <version>)*`.
3. Raise the version in the note at the top of the README to `<version>` (text and link).
4. Commit, then tag `<version>` (without `v`, like `2.4.0`).

The release workflow checks these steps and stops before publishing `:latest` if one is missing.
