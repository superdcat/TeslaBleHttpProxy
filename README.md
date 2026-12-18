# TeslaBleHttpProxy (superdcat fork)

> **Note:** This README describes the current development state (`main`, Docker `:edge`). For the latest release **2.5.0-tb.4** (Docker `:latest`) see the [README of 2.5.0-tb.4](https://github.com/superdcat/TeslaBleHttpProxy/blob/2.5.0-tb.4/README.md). What changed since then is listed in the [CHANGELOG](CHANGELOG.md). Sections marked *(unreleased)* are only in `:edge`.

> **This is a maintained fork** of [wimaha/TeslaBleHttpProxy](https://github.com/wimaha/TeslaBleHttpProxy), with changes
> ported from [Lenart12/TeslaBleHttpProxy](https://github.com/Lenart12/TeslaBleHttpProxy) (see [NOTICE](NOTICE)).
> Docker image: **`ghcr.io/superdcat/tesla-ble-http-proxy`** (linux/amd64, arm64, arm/v7, arm/v6).
>
> - **Drop-in replacement for wimaha 2.5.0**: same routes, same response envelope, same accepted bodies — evcc and the
>   Jeedom plugin [Tesla BLE](https://jeedomdocs.decastro.fr/teslable/) keep working unchanged. Changes are additions only,
>   apart from what wimaha 2.5.0 itself changed (for example `/gen_keys` and `/remove_keys` take `POST` only); the differences
>   with wimaha 2.5.0 are listed in the [CHANGELOG](CHANGELOG.md).
> - Built on the latest official [vehicle-command](https://github.com/teslamotors/vehicle-command) SDK.
> - Adds: strict request body validation (no more false success), `GET /api/proxy/1/capabilities`, optional API token,
>   `body_controller_state` through the BLE queue, abandoned requests no longer executed, and more vehicle commands
>   (climate, seats, trunks, charge schedules…) and data endpoints.
> - Versions are `X.Y.Z-tb.N` (wimaha base version + fork release number). `latest` = last release, `edge` = last build
>   of `main` (for testing).

TeslaBleHttpProxy is a program written in Go that receives HTTP requests and forwards them via Bluetooth to a Tesla vehicle. The program can, for example, be easily used together with [evcc](https://github.com/evcc-io/evcc).

The program stores the received requests in a queue and processes them one by one. This ensures that only one Bluetooth connection to the vehicle is established at a time.

## Table of Contents

- [How to install](#how-to-install)
  - [Docker compose](#docker-compose)
  - [Build yourself](#build-yourself)
- [Generate key for vehicle](#generate-key-for-vehicle)
- [Setup EVCC](#setup-evcc)
- [Authentication (optional, superdcat fork)](#authentication-optional-superdcat-fork)
- [API](#api)
  - [Vehicle Commands](#vehicle-commands)
  - [Vehicle Data](#vehicle-data)
  - [Body Controller State](#body-controller-state)
  - [Connection Status (superdcat fork)](#connection-status-superdcat-fork)
  - [Version of Proxy](#version-of-proxy)
  - [Capabilities of Proxy (superdcat fork)](#capabilities-of-proxy-superdcat-fork)
  - [Status of Proxy and Vehicles](#status-of-proxy-and-vehicles)
  - [Request limits (superdcat fork)](#request-limits-superdcat-fork)
- [Troubleshooting](#troubleshooting)

## How to install

You can either compile and use the Go program yourself or install it in a Docker container. ([detailed instruction](docs/installation.md))

### Docker compose

Below you will find the necessary contents for your `docker-compose.yml`:

```
services:
  tesla-ble-http-proxy:
    image: ghcr.io/superdcat/tesla-ble-http-proxy:latest   # or pin a release: ghcr.io/superdcat/tesla-ble-http-proxy:X.Y.Z-tb.N
    container_name: tesla-ble-http-proxy
    volumes:
      - ~/TeslaBleHttpProxy/key:/key
      - /var/run/dbus:/var/run/dbus
    restart: always
    privileged: true
    network_mode: host
    cap_add:
      - NET_ADMIN
      - SYS_ADMIN
```

Please remember to create an empty folder where the keys can be stored later. In this example, it is `~/TeslaBleHttpProxy/key`.

Pull and start TeslaBleHttpProxy with `docker compose up -d`.

**Migrating from the wimaha image:** only change the `image:` line, then run `docker compose pull && docker compose up -d`.
The `key` folder is kept: no new pairing is needed. Nothing changes for evcc or the Jeedom plugin: same URL and port, same routes, same response envelope, and `vehicle_data` still serves `charge_state` and `climate_state` by default (the other endpoints are only served when requested). To go back, restore the previous `image:` line.

**Updates:** restarting the Pi does **not** update the image. Run `docker compose pull && docker compose up -d` (with a
pinned tag, change the tag first). Release notes: [Releases](https://github.com/superdcat/TeslaBleHttpProxy/releases). Restarting the container (`docker compose restart`, `restart: always` after a reboot) keeps the image it already has: only `docker compose pull` fetches a newer one.

Note that you can optionally set environment variables to override the default behavior. See [environment variables](docs/environment_variables.md) for more information.

**Key Security:** Private keys are protected by UNIX file permissions (0600 - owner read/write only). Ensure the key directory has proper permissions and is not accessible to unauthorized users.

### Build yourself

You need Go 1.27 or newer (the `go` line of `go.mod`); the Docker image is built with `golang:1.27.2` (see the `Dockerfile`). Download the code and save it in a folder named 'TeslaBleHttpProxy'. From there, you can easily compile the program.

```
go build .
./TeslaBleHttpProxy
```

Please remember to create an empty folder called `key` where the keys can be stored later.

Note that you can optionally set environment variables to override the default behavior. See [environment variables](docs/environment_variables.md) for more information.

## Generate key for vehicle

*(Here, the simple, automatic method is described. Besides the automatic method, you can also generate the keys [manually](docs/manually_gen_key.md).)*

**Security Recommendation:** We recommend using the **Charging Manager** role for security. It provides limited access suitable for charging management and works perfectly with [evcc tesla-ble template](https://docs.evcc.io/docs/devices/vehicles#tesla-ble). The Charging Manager role can:
- Read vehicle data
- Authorize charging-related commands: `wake`, `charge_start`, `charge_stop`, `set_charging_amps`

The **Owner** role provides full access to all vehicle functions (unlock, start, etc.) and should only be used if you need non-charging functions.

To generate the required keys browse to `http://YOUR_IP:8080/dashboard`. In the dashboard you will see that the keys are missing:

<img src="docs/proxy1.png" alt="Picture of the Dashboard with missing keys." width="40%" height="40%" style="box-shadow: 0 0 10px rgba(0, 0, 0, 0.1); margin-bottom: 10px;">

Please click on `Generate` for the **Charging Manager** role (recommended for security). The keys will be automatically generated and saved. The Charging Manager key will be set as active by default.

<img src="docs/proxy2b.png" alt="Picture of the Dashboard with success message and keys." width="40%" height="40%"><br/>
<img src="docs/proxy2.png" alt="Picture of the Dashboard with success message and keys." width="40%" height="40%" style="box-shadow: 0 0 10px rgba(0, 0, 0, 0.1); margin-bottom: 10px;">

After that please enter your VIN under `Setup Vehicle`. Before you proceed make sure your vehicle is awake! So you have to manually wake the vehicle before you send the key to the vehicle.

<img src="docs/proxy3.png" alt="Picture of Setup Vehicle Part of the Dashboard." width="40%" height="40%" style="box-shadow: 0 0 10px rgba(0, 0, 0, 0.1); margin-bottom: 10px;">

The key is now sent to the vehicle. To complete the process, confirm by tapping your NFC card on the center console. (Note: There will be no message on the Tesla screen before confirmation with the NFC card.)

<img src="docs/proxy6.png" alt="Picture of success message sent add-key request." width="40%" height="40%">

You can now close the dashboard and use the proxy. 🙂

## Setup EVCC

You can use the following configuration in evcc (recommended):

```
vehicles:
  - name: tesla
    type: template
    template: tesla-ble
    title: Your Tesla (optional)
    capacity: 60 # Akkukapazität in kWh (optional)
    vin: VIN # Erforderlich für BLE-Verbindung
    url: IP # URL des Tesla BLE HTTP Proxy
    port: 8080 # Port des Tesla BLE HTTP Proxy (optional)
```

If you want to use this proxy only for commands, and not for vehicle data, you can use the following configuration. The vehicle data is then fetched via the Tesla API by evcc.

```
- name: model3
    type: template
    template: tesla
    title: Tesla
    icon: car
    commandProxy: http://YOUR_IP:8080
    accessToken: YOUR_ACCESS_TOKEN
    refreshToken: YOUR_REFRSH_TOKEN
    capacity: 60
    vin: YOUR_VIN
```

(Hint for multiple vehicle support: https://github.com/wimaha/TeslaBleHttpProxy/issues/40)

With the optional `apiToken` (see [Authentication](#authentication-optional-superdcat-fork)) the `tesla-ble` template stops working, because it has no parameter to send an `Authorization` header, and `commandProxy` is not compatible either. Leave `apiToken` unset if you use evcc.

## Authentication (optional, superdcat fork)

By default the proxy has no authentication: anyone who can reach its port can send commands to the vehicle. Set the environment variable `apiToken` to protect it (generate a token with `openssl rand -hex 32`; see [environment variables](docs/environment_variables.md#apitoken)). Setting it is recommended, especially with `location_data`, which serves the position of the vehicle, and with `charge_schedule_data` and `preconditioning_schedule_data`, which serve the location of each schedule; without a token `/api/logs` is open too and shows the coordinates sent in command bodies. When it is empty or unset, nothing else changes. A change needs a restart.

With a token set:

- `/api/1/...` and `/api/proxy/1/...` require `Authorization: Bearer <token>`, except `/api/proxy/1/version` and `/api/proxy/1/capabilities`, which stay open, and the two status routes below, which are Basic.
- The pages (`/dashboard`, `/logs`), `/api/logs*`, the status routes of the dashboard (`/api/proxy/1/status`, `/api/proxy/1/status/refresh`) and the key routes (`/gen_keys`, `/remove_keys`, `/activate_key`, `/send_key`) require HTTP Basic authentication: any user name, the token as password. A browser asks for it, and the dashboard replays it on its own requests. A Bearer token does not open these routes.
- `/` (redirect) and `/static/` stay open.
- A refused request gets HTTP 401, the usual envelope with `"reason":"unauthorized"` and a `WWW-Authenticate` header. Each refusal is logged (method, route, client address; never the credentials).

Examples (leading and trailing spaces of the token are ignored):

```
curl -H "Authorization: Bearer $TOKEN" http://IP:8080/api/1/vehicles/VIN/vehicle_data
curl -u any:$TOKEN "http://IP:8080/api/logs"
```

Clients: the Jeedom plugin [Tesla BLE](https://jeedomdocs.decastro.fr/teslable/) sends the token (one global setting of the plugin, **Jeton d'API du proxy**, used for every proxy) as `Authorization: Bearer` on the API routes and as HTTP Basic on `/api/logs`; its **Tester** button tells whether the token is accepted. The evcc `tesla-ble` template cannot send it (see [Setup evcc](#setup-evcc)).

Never put the token in a URL. The proxy speaks plain HTTP: use a reverse proxy with TLS if the network is not trusted.

## API

### Vehicle Commands

The program uses the same interfaces as the Tesla [Fleet API](https://developer.tesla.com/docs/fleet-api#vehicle-commands). Currently, the following requests are supported: 

- wake_up
- charge_start
- charge_stop
- set_charging_amps
- set_charge_limit
- auto_conditioning_start
- auto_conditioning_stop
- charge_port_door_open
- charge_port_door_close
- flash_lights
- honk_horn
- door_lock
- door_unlock
- set_sentry_mode
- set_temps
- set_preconditioning_max (superdcat fork)
- set_climate_keeper_mode (superdcat fork)
- set_cabin_overheat_protection (superdcat fork)
- set_cop_temp (superdcat fork)
- set_bioweapon_mode (superdcat fork)
- remote_seat_heater_request (superdcat fork)
- remote_seat_cooler_request (superdcat fork)
- remote_auto_seat_climate_request (superdcat fork)
- remote_steering_wheel_heater_request (superdcat fork)
- actuate_trunk
- window_control (superdcat fork)
- add_charge_schedule
- remove_charge_schedule
- set_scheduled_charging (superdcat fork)
- charge_max_range (superdcat fork)
- charge_standard (superdcat fork)
- schedule_software_update (superdcat fork)
- cancel_software_update (superdcat fork)
- adjust_volume (superdcat fork)
- media_toggle_playback (superdcat fork)
- add_precondition_schedule (superdcat fork)
- remove_precondition_schedule (superdcat fork)
- set_scheduled_departure (superdcat fork)

By default, the program will return immediately after sending the command to the vehicle. If you want to wait for the command to complete, you can set the `wait` parameter to `true`. Without `wait=true`, a request is answered with success as soon as it is queued, so an invalid body of `add_charge_schedule` or `remove_charge_schedule` is only reported (with a reason) when `wait=true` is set.

**Wake Up Behavior:** Commands **automatically wake up** the vehicle if it is asleep. You don't need to manually wake the vehicle or use any parameters - the proxy handles this automatically to ensure commands execute successfully.

#### Example Request

*(All requests with method POST.)*

Start charging:
`http://localhost:8080/api/1/vehicles/{VIN}/command/charge_start`

Start charging and wait for the command to complete:
`http://localhost:8080/api/1/vehicles/{VIN}/command/charge_start?wait=true`

Stop charging:
`http://localhost:8080/api/1/vehicles/{VIN}/command/charge_stop`

Set charging amps to 5A:
`http://localhost:8080/api/1/vehicles/{VIN}/command/set_charging_amps` with body `{"charging_amps": "5"}`

Set the charge limit to 80 %:
`http://localhost:8080/api/1/vehicles/{VIN}/command/set_charge_limit` with body `{"percent": 80}`

Turn Sentry Mode on (`false` turns it off):
`http://localhost:8080/api/1/vehicles/{VIN}/command/set_sentry_mode` with body `{"on": true}`

Set cabin temperature to 21 °C (Celsius, 15-28; `passenger_temp` is optional and defaults to `driver_temp`):
`http://localhost:8080/api/1/vehicles/{VIN}/command/set_temps` with body `{"driver_temp": 21, "passenger_temp": 21}`

Open or close the rear trunk (`front` opens the frunk; it cannot be closed remotely):
`http://localhost:8080/api/1/vehicles/{VIN}/command/actuate_trunk` with body `{"which_trunk": "rear"}`

Notes on these two commands:
- Both need a key with the **Owner** role. The car refuses them for a Charging Manager key.
- `rear` is a **toggle**: it opens a closed trunk and closes an open one. A failed `rear` command is not retried, because the car may already have moved the trunk before the reply was lost; it is reported as `result: false`. Read `closure_statuses.rear_trunk` from `body_controller_state` before sending it again.
- An invalid body (for example `driver_temp` out of range) is rejected with `result: false` before the proxy connects to the car, so it does not wake the car.

Explicitly wake up the vehicle:
`http://localhost:8080/api/1/vehicles/{VIN}/command/wake_up`

Set the cabin temperature:
`http://localhost:8080/api/1/vehicles/{VIN}/command/set_temps` with body `{"driver_temp": 21.5, "passenger_temp": 20}`

`driver_temp` is required; `passenger_temp` is optional and defaults to the driver setpoint. Values are in degrees Celsius (15 to 28, inclusive), whatever the region of the vehicle, as a number or a numeric string with a decimal point (`"21.5"`, not `"21,5"`). Other values are refused with HTTP 503 before the command is queued. These commands need the Owner role (a Charging Manager key is refused by the vehicle).

Start or stop maximum preconditioning (superdcat fork):
`http://localhost:8080/api/1/vehicles/{VIN}/command/set_preconditioning_max` with body `{"on": true}`

`on` is required; `manual_override` is optional and defaults to `false`.

Set the climate keeper mode, dog or camp mode (superdcat fork):
`http://localhost:8080/api/1/vehicles/{VIN}/command/set_climate_keeper_mode` with body `{"climate_keeper_mode": 2}`

`climate_keeper_mode` is required: 0 off, 1 on, 2 dog, 3 camp (an integer or an integer string; fractions and other values are refused with HTTP 503 before the command is queued). `manual_override` is ignored by this command: the proxy always sends `true`.

Enable or disable cabin overheat protection (superdcat fork):
`http://localhost:8080/api/1/vehicles/{VIN}/command/set_cabin_overheat_protection` with body `{"on": true, "fan_only": false}`

`on` is required; `fan_only` is optional and defaults to `false`.

Set the cabin overheat protection temperature (superdcat fork):
`http://localhost:8080/api/1/vehicles/{VIN}/command/set_cop_temp` with body `{"cop_temp": 1}`

`cop_temp` is required: 0 = 30 C (90 F), 1 = 35 C (95 F), 2 = 40 C (100 F), as documented in the Tesla [Fleet API](https://developer.tesla.com/docs/fleet-api/endpoints/vehicle-commands) (`set_cop_temp`). This command only sets the threshold; it does not turn the protection on (use `set_cabin_overheat_protection`).

Enable or disable bioweapon defense mode (superdcat fork):
`http://localhost:8080/api/1/vehicles/{VIN}/command/set_bioweapon_mode` with body `{"on": true}`

`on` is required; `manual_override` is optional and defaults to `false`.

These four commands are expected to need the Owner role (a Charging Manager key should be refused by the vehicle).

Heat a seat (superdcat fork):
`http://localhost:8080/api/1/vehicles/{VIN}/command/remote_seat_heater_request` with body `{"heater": 0, "level": 3}`

`heater` and `level` are required. `heater` is 0 front left, 1 front right, 2 second row left, 3 second row left back, 4 second row center, 5 second row right, 6 second row right back, 7 third row left, 8 third row right. `level` is 0 off, 1 low, 2 medium, 3 high.

Ventilate a front seat (superdcat fork):
`http://localhost:8080/api/1/vehicles/{VIN}/command/remote_seat_cooler_request` with body `{"seat_position": 1, "seat_cooler_level": 2}`

`seat_position` is 1 front left or 2 front right (numbering starts at 1, unlike `heater`, as in the Fleet API and Home Assistant). `seat_cooler_level` is 0 off, 1 low, 2 medium, 3 high: the proxy follows the Fleet API, whereas the official Tesla proxy subtracts 1 from it (vehicle-command issue #50).

Switch the automatic seat and climate mode of a front seat (superdcat fork):
`http://localhost:8080/api/1/vehicles/{VIN}/command/remote_auto_seat_climate_request` with body `{"auto_seat_position": 1, "auto_climate_on": true}`

`auto_seat_position` is 1 front left or 2 front right; `auto_climate_on` is required.

Heat the steering wheel (superdcat fork):
`http://localhost:8080/api/1/vehicles/{VIN}/command/remote_steering_wheel_heater_request` with body `{"on": true}`

All the keys are required. The integer keys (`heater`, `level`, `seat_position`, `seat_cooler_level`, `auto_seat_position`) accept an integer or an integer string (`2.0` is accepted); fractions and out-of-range values are refused with HTTP 503 before the command is queued. `auto_climate_on` and `on` accept a boolean or `"true"`/`"false"`. There is no alias: `remote_seat_heater_request` does not read `seat_position`. The climate must be on, as documented by the Fleet API. Seats of the third row and the second row backrests only exist on equipped models; otherwise the vehicle refuses the command. These commands are expected to need the Owner role (a Charging Manager key should be refused by the vehicle).

Open the rear trunk or the frunk:
`http://localhost:8080/api/1/vehicles/{VIN}/command/actuate_trunk` with body `{"which_trunk": "rear"}` or `{"which_trunk": "front"}`

`which_trunk` is required (there is no default: an empty body is refused with HTTP 503 before the command is queued). `rear` **toggles** the trunk: it opens a closed trunk and closes an open power trunk, so read `body_controller_state` (`closure_statuses.rear_trunk`) before sending it again. A failure of `rear` is **never retried** (a retry after a lost reply would undo the opening) and may close the BLE connection (the next command then reconnects, which takes a few seconds); with `wait=false` no error is reported at all, so do not resend blindly. `front` opens the frunk; there is no remote way to close it, and it keeps the 3 attempts of the other commands.

Vent or close the windows (superdcat fork):
`http://localhost:8080/api/1/vehicles/{VIN}/command/window_control` with body `{"command": "vent"}` or `{"command": "close"}`

`command` is required. `lat` and `lon` (degrees, `lat` -90 to 90, `lon` -180 to 180) are accepted for compatibility with the Fleet API and validated, but **not sent** to the vehicle, which needs no position over BLE: omit them. A request body is logged by the proxy, so avoid sending coordinates. These two commands wake the vehicle up like the others, are expected to need the Owner role (a Charging Manager key should be refused by the vehicle), and open the vehicle to anyone who can reach the proxy: set an `apiToken`. Values of `which_trunk` and `command` are case-insensitive and surrounding spaces are ignored; anything else is refused with HTTP 503.

Add a charge schedule:
`http://localhost:8080/api/1/vehicles/{VIN}/command/add_charge_schedule` with body `{"id": 1767225600, "days_of_week": "mon,wed,fri", "start_time": 1380, "end_time": 360, "enabled": true, "lat": 48.8566, "lon": 2.3522}`

Remove a charge schedule:
`http://localhost:8080/api/1/vehicles/{VIN}/command/remove_charge_schedule` with body `{"id": 1767225600}`

Set the scheduled charging (superdcat fork):
`http://localhost:8080/api/1/vehicles/{VIN}/command/set_scheduled_charging` with body `{"enable": true, "time": 120}`

`add_charge_schedule` follows the Fleet API. `days_of_week` is required: a comma-separated list of days (`mon,wed,fri`, `monday`, `tue`/`tues`, `thu`/`thurs`; case-insensitive, spaces around a name ignored; `All` and `Weekdays` can be mixed in) or a bitmask from 1 to 127 (Sunday is 1, Monday 2, ... Saturday 64). `start_time` and `end_time` are minutes after midnight (0 to 1439, the vehicle's local time); an end before the start means the next day. `start_enabled` and `end_enabled` are optional and default to the presence of the matching time; at least one must be true. `one_time` is optional (false). `enabled`, `lat` and `lon` are required: the coordinates (-90 to 90, -180 to 180) are sent to the vehicle and set the location of the schedule. `name` is not supported and is ignored. Numbers and booleans can be sent as strings; a wrong type, an unknown day or an out-of-range value is refused with HTTP 503 before the command is queued, whatever `wait` is. Compared with the official Tesla proxy, which leaves the validation to the vehicle, a missing `enabled`, `lat` or `lon`, a time out of range and two switches off are refused.

`id` identifies the schedule (an existing `id` is updated, not duplicated) and is optional. If it is absent, `null` or 0, the proxy generates one when the command is queued (the Unix time in seconds, one more if two are generated in the same second): the retries of the command reuse it. It is **not returned** in the response: it is written in the logs ("Generated charge schedule id", "Executing command"). **Send your own `id`** (for example the Unix time: a JSON number up to 9007199254740991, or a decimal string up to 18446744073709551615), keep it, and use it to remove the schedule; a client that resends a request without `id` after a lost answer creates a second schedule. The existing schedules, with their `id`, are read with the `charge_schedule_data` vehicle data endpoint (after the `vehicleDataCacheTime` cache expires).

`remove_charge_schedule` or `remove_precondition_schedule` requires `id` (1 or more). `set_scheduled_charging` requires `enable`; `time` (0 to 1439, minutes after midnight) is required when `enable` is true. Tesla recommends against `set_scheduled_charging` since firmware 2024.26 (prefer `add_charge_schedule`); the vehicle may accept it without effect. These commands wake the vehicle up like the others and are expected to need the Charging Manager or Owner role (to be confirmed on a vehicle). The proxy **logs the request body in clear text, coordinates included** (logs and `/api/logs`, which is open when no `apiToken` is set): set an `apiToken`.

Complementary commands (superdcat fork), all sent to the vehicle like the others (it is woken up if needed):

- `charge_max_range` and `charge_standard` (no body): charge up to the maximum or the standard range. They are expected to need the Charging Manager or Owner role (same vehicle message as `charge_start`; to be confirmed on a vehicle). `charge_standard` answers with a success when the vehicle says `already_started` (the charge limit is already at or below the standard limit): this text is documented by the Fleet API but is not in the SDK, **to be confirmed on a vehicle**.
- `schedule_software_update` with body `{"offset_sec": 3600}` and `cancel_software_update` (no body). `offset_sec` is required, an integer from 0 to 2147483647 as a number or a string without spaces. 0 starts the installation right after the countdown of the vehicle, and it cannot be cancelled once started. Owner role expected.
- `adjust_volume` with body `{"volume": 5}`: `volume` is required, a number from 0 to 10 (decimals and numeric strings accepted, spaces ignored). The Fleet API documents 0 to 11, but the SDK refuses more than 10 over BLE: a larger value is refused with HTTP 503 instead of being lowered. The vehicle needs a user present (Fleet API). Owner role expected.
- `media_toggle_playback` (no body): toggles play and pause. As it is a toggle it is **never retried** after a failure, and with `wait=false` a failure is not reported to the client. Owner role expected.
- `add_precondition_schedule` with body `{"id": 1767225600, "days_of_week": "mon,wed,fri", "precondition_time": 450, "enabled": true, "lat": 48.8566, "lon": 2.3522}` and `remove_precondition_schedule` with body `{"id": 1767225600}`. Same rules as the charge schedules (`days_of_week`, `id`, `lat`/`lon`, generated `id` written in the logs as "Generated precondition schedule id", the generator is shared): `precondition_time` is required (0 to 1439, minutes after midnight), `enabled`, `lat` and `lon` are required, `one_time` is optional, `name` is ignored. The coordinates are logged in clear text with the request (set an `apiToken`). A schedule you add or remove only shows up in `preconditioning_schedule_data` after the cache expires. Owner role expected.
- `set_scheduled_departure` with body `{"enable": true, "departure_time": 450, "preconditioning_enabled": true, "preconditioning_weekdays_only": false, "off_peak_charging_enabled": true, "off_peak_charging_weekdays_only": false, "end_off_peak_time": 360}`: `enable` is required; `false` clears the scheduled departure. With `enable` true, `departure_time` (0 to 1439, minutes after midnight) is required, and `end_off_peak_time` (0 to 1439) when `off_peak_charging_enabled` is true; the other fields are optional booleans (false when absent). A `*_weekdays_only` is **ignored** when its `*_enabled` is false (on purpose, unlike the official proxy where `weekdays_only` alone means weekdays). Types and ranges of every field present are checked even when `enable` is false, then ignored. Tesla recommends against it since firmware 2024.26 (prefer the schedules); the vehicle may accept it without effect. Owner role expected.

For the commands without body any body is ignored. An invalid body is refused with HTTP 503 `invalid request body: ...` before the command is queued, with or without `wait`.

### Vehicle Data

The vehicle data is fetched from the vehicle and returned in the response in the same format as the [Fleet API](https://developer.tesla.com/docs/fleet-api/endpoints/vehicle-endpoints#vehicle-data). Since a ble connection has to be established to fetch the data, it takes a few seconds before the data is returned.

**Caching:** VehicleData responses are cached in memory for faster subsequent requests. Each endpoint (e.g., `charge_state`, `climate_state`) is cached separately per VIN. The cache time can be configured via the `vehicleDataCacheTime` environment variable (default: 30 seconds). If all requested endpoints are cached and valid, the response is returned immediately without establishing a BLE connection.

**Wake Up Behavior:** By default, the car is **not** automatically woken up before fetching vehicle data. This allows for efficient data retrieval when the vehicle is already awake. If your vehicle is asleep and you need to wake it up first, you can use the `wakeup=true` parameter. The proxy uses intelligent caching to minimize unnecessary wakeup calls - if the vehicle was confirmed awake within the last 9 minutes, the sleep status check is skipped.

*(since 2.5.0-tb.4)*

`wakeup=true` wakes the vehicle, so a browser request that comes from another website is refused with `403`, like a cross-site `POST` (see [Dashboard buttons return 403 Forbidden](#dashboard-buttons-return-403-forbidden)). evcc, the Jeedom plugin, curl and Home Assistant are not affected, and neither is a page whose origin is in [`trustedOrigins`](docs/environment_variables.md#trustedorigins). This **reduces** the risk and does not close it: a browser sends `Sec-Fetch-Site` only to an HTTPS or `localhost` address, and no `Origin` on a `no-cors` request (an image, a navigation), so on a proxy reached over plain HTTP on your network such a request can still wake the vehicle. DNS rebinding also gets past the protection of the `POST` requests (`Origin` then equals `Host`). Only an [`apiToken`](#authentication-optional-superdcat-fork) really protects it.

#### Example Request

*(All requests with method GET.)*

Get vehicle data:
`http://localhost:8080/api/1/vehicles/{VIN}/vehicle_data`

Get vehicle data with automatic wakeup:
`http://localhost:8080/api/1/vehicles/{VIN}/vehicle_data?wakeup=true`

By default you will receive the following data:

- charge_state
- climate_state

#### Summary of the endpoints

The endpoints accepted by `vehicle_data` (names are case-sensitive; the live list is `vehicle_data_endpoints` of `/api/proxy/1/capabilities`):

| Endpoint | Content | Units | In the default response | Personal data |
|---|---|---|---|---|
| `charge_state` | Charge level, limit, power, current, voltage, time to full, charge port | Ranges (`battery_range`, `ideal_battery_range`, `est_battery_range`, `charge_miles_added_*`) in miles, as sent by the vehicle | yes | no |
| `climate_state` | Cabin and outside temperatures, setpoints, climate on/off, seat and steering wheel heating, overheat protection | Degrees Celsius | yes | no |
| `drive_state` | Shift state, speed, power, odometer | `odometer` in miles; `speed` as sent by the vehicle (mph) | no | no |
| `closures_state` | Doors, trunks, windows, sunroof, lock, user presence, sentry mode | Booleans and enums | no | no |
| `tire_pressure` | Four tire pressures, warnings, recommended cold pressures | Bar (no conversion); times in Unix seconds | no | no |
| `software_update` | Status, scheduled time, download and install progress, version | Times of the schedule in milliseconds; durations in seconds | no | no |
| `location_data` | Latitude, longitude, heading, place name | Degrees (WGS-84) | no | **yes** (position) |
| `charge_schedule_data` | Charge schedules (with their `id`), window, buffer | Minutes after midnight; days as a bitmask | no | **yes** (location of each schedule) |
| `preconditioning_schedule_data` | Preconditioning schedules (with their `id`) | Minutes after midnight; days as a bitmask | no | **yes** (location of each schedule) |

Set an `apiToken` when you use the endpoints flagged as personal data (see [Authentication](#authentication-optional-superdcat-fork)). `body_controller_state` is a separate route (see [Body Controller State](#body-controller-state)).

If you want to receive specific data, you can add the endpoints to the request. This also lets you request additional endpoints that are not part of the default response, such as `drive_state` (which includes the `odometer` field in miles, delivered over BLE in the drive state). For example:

`http://localhost:8080/api/1/vehicles/{VIN}/vehicle_data?endpoints=charge_state`

Request the drive state including the odometer:
`http://localhost:8080/api/1/vehicles/{VIN}/vehicle_data?endpoints=drive_state`

Get specific data with automatic wakeup:
`http://localhost:8080/api/1/vehicles/{VIN}/vehicle_data?endpoints=charge_state&wakeup=true`

This is recommended if you want to receive data frequently, since it will reduce the time it takes to receive the data.

**`drive_state` (superdcat fork):** `drive_state` returns `timestamp`, `shift_state` (`P`, `R`, `N`, `D`, or an empty string when the vehicle does not report it), `speed`, `power` and `odometer`; the `odometer` is in **miles** (convert it to km by multiplying by 1.609344). It is not part of the default response. The vehicle has to be awake: nothing is woken up unless you pass `wakeup=true`, and the values come from the cache for up to `vehicleDataCacheTime` seconds, so they are not real-time. An unknown endpoint makes the whole request fail with `503` (`The endpoint "x" is not supported.`), names are case-sensitive, and `drive` or hyphenated names are not accepted (as in wimaha 2.3.0). A key can be missing from a response if its read failed while another endpoint was served from the cache. The endpoints accepted are listed in `vehicle_data_endpoints` of `/api/proxy/1/capabilities`.

**`closures_state` (superdcat fork):** `closures_state` returns `timestamp`, the six `door_open_*` booleans (`driver_front`, `driver_rear`, `passenger_front`, `passenger_rear`, `trunk_front`, `trunk_rear`), the four `window_open_*` booleans (`driver_front`, `passenger_front`, `driver_rear`, `passenger_rear`), `sun_roof_state` (`Unknown`, `Calibrating`, `Closed`, `Open`, `Moving`, `Vent`) and `sun_roof_percent_open`, `locked`, `is_user_present`, `valet_mode`, `sentry_mode_state` (`Off`, `Idle`, `Armed`, `Aware`, `Panic`, `Quiet`), `sentry_mode`, `tonneau_state` (`CLOSURESTATE_*`), `tonneau_percent_open` and `tonneau_in_motion`. Every field is always present: a boolean or number the vehicle does not report is `false` or `0`, so `false` may mean *not reported*; only the enum keys signal an absent value, with `"<nil>"` (a vehicle without sunroof, sentry mode or tonneau) or an empty string when the vehicle sends the enum without a value. `sentry_mode` is `true` for `Armed`, `Aware`, `Panic` and `Quiet`, and `false` for `Off`, `Idle` and when the state is not reported; read `sentry_mode_state` for the exact activation state. The same rules as `drive_state` apply: not part of the default response, the vehicle has to be awake (nothing is woken up unless you pass `wakeup=true`), the values come from the cache for up to `vehicleDataCacheTime` seconds, and an unknown endpoint makes the whole request fail with `503`. To read doors, trunks and the lock state without waking the vehicle, use `body_controller_state`. Set `apiToken` if the network is not trusted.

**`tire_pressure` (superdcat fork):** `tire_pressure` returns `timestamp`, the four pressures `tpms_pressure_fl`, `_fr`, `_rl` and `_rr`, their last-seen times `tpms_last_seen_pressure_time_*`, the warnings `tpms_hard_warning_*` and `tpms_soft_warning_*` (`fl`, `fr`, `rl`, `rr`: front/rear, left/right) and the recommended cold pressures `tpms_rcp_front_value` and `tpms_rcp_rear_value`. Pressures are in **bar**, exactly as the vehicle sends them (no conversion; multiply by 14.5038 for psi, by 100 for kPa); times are Unix seconds. Every field is always present: a pressure the vehicle does not report is `0` (not a reading), a time `0` and a warning `false`. Not part of the default response; the vehicle has to be awake and the values come from the cache for up to `vehicleDataCacheTime` seconds, as for `drive_state`.

**`software_update` (superdcat fork):** `software_update` returns `timestamp` (Unix seconds), `status`, `scheduled_time_ms`, `warning_time_remaining_ms` (both in **milliseconds**, as sent by the vehicle), `expected_duration_sec`, `download_perc`, `install_perc` and `version`. `status` is one of `Unknown`, `Installing`, `Scheduled`, `Available`, `DownloadingWifiWait` and `Downloading` (the names of the vehicle protocol, not those of the Fleet API); it is also `Unknown` when the vehicle returns no status. Numbers and `version` not reported are `0` and an empty string. Same rules as `drive_state`: not part of the default response, vehicle awake, 30 s cache, and an unknown endpoint makes the whole request fail with `503`.

Read `tire_pressure` and `software_update` in a request of their own, not together with `charge_state`: if the vehicle refuses one category, the whole request fails. To combine endpoints, encode the semicolon as `%3B` (`?endpoints=tire_pressure%3Bsoftware_update`); a raw `;` makes Go drop the whole parameter and the default endpoints are served, without any error.

**`location_data` (superdcat fork):** `location_data` returns `timestamp` (Unix seconds), `latitude` and `longitude` (degrees, plain WGS-84 coordinates; the native, China-corrected and raw GPS coordinates of the vehicle are not exposed), `heading` (degrees), `gps_as_of` (as sent by the vehicle, Unix seconds expected), `homelink_nearby` and `location_name` (approximate place name, may be empty). Every field is always present: a value the vehicle does not report is `0`, `false` or an empty string; `gps_as_of` `0` together with a latitude and longitude of `0` means *no position*. `homelink_nearby` is only reported by vehicles with HomeLink, so `false` means *not nearby* **or** *not supported*. The same rules as `drive_state` apply: not part of the default response, the vehicle has to be awake (nothing is woken up unless you pass `wakeup=true`), the values come from the cache for up to `vehicleDataCacheTime` seconds, and an unknown endpoint makes the whole request fail with `503`; read it in a request of its own. **This is personal data**: without `apiToken` anyone on the network can read it, so setting `apiToken` is strongly recommended (the proxy logs a reminder at startup). The position read is never logged, but the coordinates you *send* in command bodies (`add_charge_schedule`, `window_control`) are, and the last position read is kept in memory for the cache. Unlike the Fleet API, where `location_data` enriches `drive_state`, it is a separate `location_data` object here. Example: `GET /api/1/vehicles/<VIN>/vehicle_data?endpoints=location_data`; to combine endpoints encode the semicolon as `%3B` (`?endpoints=charge_state%3Blocation_data`).

**`charge_schedule_data` and `preconditioning_schedule_data` (superdcat fork):** `charge_schedule_data` returns `timestamp` (Unix seconds), `charge_schedules` (the list), `charge_schedule_window`, `charge_buffer`, `max_num_charge_schedules`, `next_schedule` and `show_schedule_complete_state`; `preconditioning_schedule_data` returns `timestamp`, `precondition_schedules`, `preconditioning_schedule_window`, `max_num_precondition_schedules` and `next_schedule`. A charge schedule has `id`, `name`, `days_of_week`, `start_enabled`, `start_time`, `end_enabled`, `end_time`, `one_time`, `enabled`, `latitude` and `longitude`; a preconditioning schedule has `id`, `name`, `days_of_week`, `precondition_time`, `one_time`, `enabled`, `latitude` and `longitude`. `days_of_week` is a bitmask (Sunday 1, Monday 2, ... Saturday 64, 127 = every day: the same coding as `add_charge_schedule`). Times are minutes after midnight in the vehicle's local time; an end before the start means the next day. `id` is a JSON number, exact up to 18446744073709551615: above 9007199254740991 a JavaScript client loses precision, so send it back as a decimal string to `remove_charge_schedule`. An empty list is `[]`. Every field is always present: a value the vehicle does not report is `0`, `false` or an empty string, and a `*_window` all at zero (`id` `0`) means *not reported*. `next_schedule`, `charge_buffer`, `show_schedule_complete_state` and the `*_window` objects are served as the vehicle sends them; their meaning is not documented. The coordinates are the location of each schedule: **personal data**, so setting `apiToken` is recommended; the response is never logged. The same rules as `drive_state` apply: not part of the default response, the vehicle has to be awake (nothing is woken up unless you pass `wakeup=true`), the values come from the cache for up to `vehicleDataCacheTime` seconds, and an endpoint the vehicle refuses (firmware older than 2024.26) makes the whole request fail with `503`: read these endpoints in a request of their own. **A schedule you add or remove only shows up after the cache expires.** Example: `GET /api/1/vehicles/<VIN>/vehicle_data?endpoints=charge_schedule_data`; to combine endpoints encode the semicolon as `%3B` (`?endpoints=charge_schedule_data%3Bpreconditioning_schedule_data`).

### Body Controller State

The body controller state is fetched from the vehicle and returnes the state of the body controller. The request does not wake up the vehicle. In this fork it goes through the BLE command queue (VCSEC domain): it waits for the command in progress and reuses its connection for the same VIN, and answers `503` with `context deadline exceeded` when the queue stays busy for more than 15 seconds (`features.body_controller_state_queued` in the capabilities). The following information is returned:

*(since 2.5.0)*

The request goes through the same queue as commands, so there is only ever one Bluetooth connection to the vehicle. If a connection is already open, it is answered on it right away. If the proxy is busy with another command (for example retrying while the vehicle is out of range), the request waits for at most 15 seconds and then answers with an error.

*(since 2.5.0-tb.4)*

In this fork, requests for the same VIN made while a read is in progress **share its answer** instead of queuing again: twenty clients polling at once cause one read of the vehicle, and all get the same answer (a client that arrives when the 15 seconds of that read are nearly spent gets its own read). At most one read is in the BLE queue at a time (all VINs together), so a command waits behind one read at most (a read of a vehicle out of range lasts about 6 seconds), and beyond two reads waiting for their turn a new read is refused at once with `503` and `command queue is full, the vehicle is not reachable at the moment`. A read abandoned by every client is not sent. A VIN that is not valid is refused at once (see [Request limits](#request-limits-superdcat-fork)).

- `vehicleLockState`
  - `VEHICLELOCKSTATE_UNLOCKED`
  - `VEHICLELOCKSTATE_LOCKED`
  - `VEHICLELOCKSTATE_INTERNAL_LOCKED`
  - `VEHICLELOCKSTATE_SELECTIVE_UNLOCKED`
- `vehicleSleepStatus`
  - `VEHICLE_SLEEP_STATUS_UNKNOWN`
  - `VEHICLE_SLEEP_STATUS_AWAKE`
  - `VEHICLE_SLEEP_STATUS_ASLEEP`
- `userPresence`
  - `VEHICLE_USER_PRESENCE_UNKNOWN`
  - `VEHICLE_USER_PRESENCE_NOT_PRESENT`
  - `VEHICLE_USER_PRESENCE_PRESENT`

#### Request

*(All requests with method GET.)*

Get body controller state:
`http://localhost:8080/api/1/vehicles/{VIN}/body_controller_state`

### Connection Status (superdcat fork)

Tells whether the vehicle is in Bluetooth range and with which signal, **without waking it up**:
`http://localhost:8080/api/proxy/1/vehicles/{VIN}/connection_status`

*(Method GET only; body and parameters are ignored. With `apiToken` set, send it as a Bearer token.)* Adapted from Lenart12/TeslaBleHttpProxy (commits 6ca3e0e and b971a05) and rewritten for the queue of this proxy.

The request goes through the BLE command queue and makes **one scan** of the radio announcements of the vehicle: no connection, no session, no wake-up. It waits for the command in progress, and answers `503` with `context deadline exceeded` when the queue stays busy so long that the scan cannot finish within 15 seconds. The scan lasts `scanTimeout` seconds (5 when it is 0). The answer is never cached (`Cache-Control: no-cache, no-store, must-revalidate`). A vehicle seen:

```json
{"response":{"result":true,"reason":"The request was successfully processed.","vin":"<VIN>","command":"connection_status","response":{"local_name":"S0123456789abcdefC","connectable":true,"address":"aa:bb:cc:dd:ee:ff","rssi":-67,"operated":false}}}
```

- `local_name`: Bluetooth name of the vehicle (derived from the VIN).
- `connectable`: the vehicle accepts a connection. `false` together with an `rssi` usually means it has reached its limit of connected devices (see [BLE Device Limit](#ble-device-limit-maximum-3-devices)).
- `address`: Bluetooth address (MAC) of the vehicle, or `null`. **It is exposed to everyone who can reach the proxy when no `apiToken` is set.**
- `rssi`: signal strength in dBm (about -30 very close, -100 very weak), or `null`.
- `operated`: `true` when the proxy already holds a connection to this vehicle (the connection of a command that keeps it open for about 29 seconds, or `connectionTimeout`; not `body_controller_state`, whose VCSEC connection is closed right away, so `operated` is never `true` just after a `body_controller_state`): it then answers without scanning, with the scan that opened that connection, so `rssi` can be as old as the connection hold (29 seconds by default, `connectionTimeout`).

**Vehicle not seen** (`200`, `result` true): `connectable` `false`, `address` and `rssi` `null`, `operated` `false`, and `local_name` is the name expected for the VIN (a VIN that does not exist shows up here). **`rssi: null` is the rule to read a vehicle as out of range.** It takes the whole scan window (up to `scanTimeout`; about 6 seconds in total with the queue loop).

*(since 2.5.0-tb.4)*

A VIN that cannot belong to a vehicle (not 17 characters of digits and capital letters without I, O and Q) is answered as a vehicle that was not seen **at once, without a scan**.

Errors (`503`, `result` false): `BleControl is not initialized. Maybe private.pem is missing.`; `context deadline exceeded` (queue busy, or the 15 seconds elapsed during the scan: **it never means that the vehicle is out of range**, a vehicle that is not seen answers `200`); `context canceled` (the client hung up); `failed to scan for vehicle: <error>` (Bluetooth adapter or scan error). With a `scanTimeout` above about 13 seconds, a vehicle that is not seen answers `503 context deadline exceeded`.

Differences with Lenart12/TeslaBleHttpProxy: same route and same five fields, but the proxy does not retry a failed scan; when the open connection belongs to another VIN it is closed, then the vehicle is scanned; the answer is never cached; a request that ends is never reported as "not seen"; the scan lasts 5 seconds when `scanTimeout` is 0 (Lenart12 scans without end). `POST .../command/connection_status` still answers `not supported`.

**Load and security.** Each scan occupies the queue for about 1 second (queue loop) plus the scan (up to `scanTimeout` when the vehicle is not seen, about 6 seconds in total), during which no command is sent. Without `apiToken`, anyone who can reach the proxy can send many requests. **Set `apiToken`** (a Bearer is then required) and poll sparingly (once per minute is plenty). Probing two VINs alternately closes the open connection each time and forces reconnections for the commands that follow.

*(since 2.5.0-tb.4)*

Calls for the same VIN that overlap share one scan, at most one scan is in the queue at a time and a third waiting scan is refused at once (see [Request limits](#request-limits-superdcat-fork)): a burst of `body_controller_state` or `connection_status` scans no longer fills the 50 places of the queue (it could in about 5 minutes before; `vehicle_data` and the dashboard refresh are neither shared nor capped), and a command waits behind one scan at most.

### Version of Proxy

Get version of proxy:
`http://localhost:8080/api/proxy/1/version`

The response will contain the version of the proxy (`version`) and, in this fork, the `flavor` (`superdcat`).

### Capabilities of Proxy (superdcat fork)

Get what this proxy supports:
`http://localhost:8080/api/proxy/1/capabilities`

The route answers without a vehicle, without Bluetooth and without an installed key. The `response` object contains:

- `api`: version of the `/api/proxy/1/` routes (stays 1 while changes only add things).
- `version`, `flavor`: as in the version route.
- `commands`: the Fleet vehicle commands supported by the proxy (the legacy route commands `vehicle_data` and `session_info` are not listed).
- `vehicle_data_endpoints`: the endpoints accepted by `vehicle_data`.
- `proxy_routes`: the proxy-specific routes under `/api/proxy/1/` (last path segment): `capabilities`, `connection_status`, `refresh` (`/status/refresh`), `status` and `version`.
- `features`: `strict_body_validation`, `body_controller_state_queued`, `auth_required`.
- `key_role`: role of the active key (`owner` or `charging_manager`), or an empty string when no key is installed for it.

`auth_required` is `true` when `apiToken` is set. The version and capabilities routes stay open with a token (`key_role` included), so that a client can discover the proxy before sending its token.

The lists are sorted but must be read as sets (the order is not part of the contract). The wimaha and Lenart12 proxies answer 404 on this route.

### Status of Proxy and Vehicles

*(since 2.5.0)*

The dashboard (`http://localhost:8080/dashboard`) shows the status of the proxy and of each vehicle it has talked to: connection, sleep state, battery and charging, climate, lock state, and the last successful contact and last error. Every block shows when its data was fetched. Opening or auto-updating the dashboard never contacts the vehicle; it only shows what the proxy already knows, for example from evcc polling `vehicle_data`. **Refresh** fetches current data without waking the vehicle; **Wake & refresh** wakes it first (after a confirmation).

The same information as JSON, without contacting the vehicle:
`http://localhost:8080/api/proxy/1/status`

To fetch current `charge_state` and `climate_state` for the dashboard (bypasses the cache, the result is cached like any `vehicle_data` response):
`POST http://localhost:8080/api/proxy/1/status/refresh` with form fields `vin` and `wakeup` (`true` wakes the vehicle if it is asleep, default `false`). Since 2.5.0-tb.4 it gives up after 90 seconds (`503`, `context deadline exceeded`) instead of waiting for ever.

**Login (superdcat fork):** with an [`apiToken`](#authentication-optional-superdcat-fork) set, the dashboard and these two endpoints require HTTP Basic authentication (any user name, the token as password), like `/api/logs`. Without it, like the rest of the API, they have no authentication: anyone who can reach the proxy on your network can see the VIN, battery, charging and climate data, and can wake the vehicle or send commands. Web pages opened in a browser cannot send commands (see [Dashboard buttons return 403 Forbidden](#dashboard-buttons-return-403-forbidden)); a `GET` that wakes the vehicle is only partly blocked (see `wakeup=true`, Wake Up Behavior). Run the proxy only in a network you trust, and do not expose its port to the internet; if you need remote access, put it behind a VPN or a reverse proxy with authentication.

### Request limits (superdcat fork)

*(since 2.5.0-tb.4)*

Limits that protect the BLE queue and the proxy from requests that cannot be useful. Routes, verbs, fields and HTTP codes of the API do not change; only requests that were wrong or abusive are answered differently, except the wake-up `GET` sent by a page of another website (see `wakeup=true` under Wake Up Behavior).

- **VIN.** `body_controller_state`, `vehicle_data`, `command` and `connection_status` check the VIN before any scan or queue: 17 characters, digits and capital letters except `I`, `O` and `Q` (the check digit is not verified). The `reason` never repeats the VIN, only what is wrong with it: `Vehicle is not in range: invalid VIN (3 characters instead of 17)` or `Vehicle is not in range: invalid VIN (character 9 is not allowed)`, with `503` (the start of the text is the one of a vehicle out of range, which clients already handle). It applies to a `command` with `wait=false` too, which used to answer `200` and fail in the background. `connection_status` answers a vehicle that was not seen (`200`, `rssi` `null`) without scanning. The dashboard form of `send_key` refuses it with a message; a VIN in lower case is not converted on the API routes (a vehicle is never found under it). Without a key, `BleControl is not initialized. Maybe private.pem is missing.` stays the answer.
- **Shared reads.** See [Body Controller State](#body-controller-state) and [Connection Status](#connection-status-superdcat-fork): one read for simultaneous requests of the same VIN, one read in the BLE queue at a time, two waiting at most. `vehicle_data` and the dashboard refresh are neither shared nor capped.
- **Request bodies.** A body is read in full and limited to 65 536 bytes (`64 KiB`; the largest legitimate body is a few hundred bytes). A `command` with a larger body, or whose body was not received in full, is refused with `503` and `invalid request body: larger than 65536 bytes` or `invalid request body: could not be read`, also for a command that takes no body: nothing cut short is executed.
- **Server delays.** The HTTP headers must arrive within 10 seconds, the whole request within 30 seconds, and a keep-alive connection with no request is closed after 120 seconds. The pages and logs (`/`, `/dashboard`, `/logs`, `/api/logs`, `/api/logs/stats`, `/static/`, `/api/proxy/1/version`, `/api/proxy/1/capabilities`, `/api/proxy/1/status`) must be read within 30 seconds of the start of the answer (an absolute delay, not one of inactivity): a client that stops reading is disconnected. There is no limit on the answer of the vehicle routes and of the forms, because a command with `wait=true` may wait up to 90 seconds for the vehicle.
- **Headers.** The headers of a request are limited to 64 KiB; beyond, the answer is `431` and no handler runs.
- **Dashboard refresh.** `POST /api/proxy/1/status/refresh` gives up after 90 seconds, the longest wait the proxy admits for a command: it answers `503` with `context deadline exceeded` and the read is skipped by the queue. `vehicle_data` itself has no deadline of its own. With a `connectionTimeout` above about 35 seconds, a refresh may be cut before the vehicle answers.
- **Key forms.** `POST /gen_keys` and `POST /remove_keys` read their form in full before doing anything. A form that cannot be read (body cut short, a `Content-Length` larger than what was sent, a body over 64 KiB, a malformed `Content-Type`, a badly encoded URL) changes no key: the dashboard shows `The form could not be read in full: no key was generated` (or `removed`), and the request is retried by the user.
- **Panic of a shared read.** A panic in the processing of a read shared by `body_controller_state` or `connection_status` (not in the Bluetooth loop) is caught and logged; every client waiting for it gets `503` with `internal error of the proxy during the read, please retry`, and the next request is served normally.
- **Logs.** Text taken from the URL (command, endpoint) is shortened to 64 characters in a `reason` and non-printable characters are replaced by `?`; a VIN that is not valid is never written to the logs. A request body larger than 1024 bytes once decoded is summarized (number of keys and the first 256 characters) in the in-memory log and `/api/logs`; a normal body stays a JSON object.

## Troubleshooting

### Vehicle Requirements

TeslaBleHttpProxy requires your Tesla vehicle to support **Phone Key** functionality, as it relies on Bluetooth Low Energy (BLE) for communication. Most Tesla models from 2021 onward support Phone Key, but some older models (e.g., Model X 2015–2020) may not. Please verify Phone Key support in your Tesla app or consult Tesla's [Vehicle Keys Support Page](https://www.tesla.com/support/tesla-vehicle-keys) before setting up the proxy.

### Connection Timeouts

Due to BLE's power-saving design, Tesla vehicles may terminate connections after ~30 seconds, causing "connection timeout" logs. This is normal, and the proxy reconnects automatically, ensuring EVCC or other integrations work without issues. Keep the proxy device within ~5-10 meters of the vehicle for reliable connections.

### Errors specific to the superdcat fork

| Symptom | Cause | What to do |
|---|---|---|
| HTTP 503, `"reason":"invalid request body: ..."` | The body of a command is invalid (missing key, wrong type, value out of range). The command is refused **before** it is queued, with or without `wait`; the text after the colon names the key. | Fix the body as described in [Vehicle Commands](#vehicle-commands). Wimaha 2.3.0 reported such a body as a success. |
| HTTP 503, `"reason":"Vehicle is not in range: invalid VIN (...)"` (since 2.5.0-tb.4) | The VIN of the URL is not 17 characters of digits and capital letters without I, O and Q. The vehicle is not contacted. | Fix the VIN. With `wait=false`, such a request used to be answered `200` and fail in the background; it is now refused at once. |
| HTTP 503, `"reason":"invalid request body: larger than 65536 bytes"` or `"... could not be read"` (since 2.5.0-tb.4) | The body of a command is larger than 64 KiB, or the connection broke before it was received in full. Nothing is sent to the vehicle. | Send the small JSON body described in [Vehicle Commands](#vehicle-commands) and retry. |
| HTTP 401, `"reason":"unauthorized"`, `WWW-Authenticate` header | `apiToken` is set and the request carries no valid token. | Send `Authorization: Bearer <token>` (or HTTP Basic with the token as password for pages and `/api/logs`). For the Jeedom plugin, enter the same value in its **Jeton d'API du proxy** setting and click **Tester**. A client that cannot send it (evcc `tesla-ble` template) stops working: unset `apiToken` and restart the proxy. |
| The proxy stops at startup, the log says `Cannot start with this Bluetooth adapter` and `invalid btAdapter "..."` | `btAdapter` is not `hci0` to `hci15` (lower case, no leading zero). With `restart: always` the container restarts in a loop. | Fix or empty `btAdapter` (see [environment variables](docs/environment_variables.md#btadapter)), then recreate the container. |
| The proxy stops at startup, the log says `Bluetooth adapter "hciN" (btAdapter) cannot be opened` | The adapter does not exist or cannot be opened. | Check the names with `btmgmt info` or `hciconfig -a`. If the message mentions `CAP_NET_ADMIN`, grant the capability (`cap_add: NET_ADMIN` with Docker, or the `setcap` command shown in the message). |
| A command is refused by the vehicle (the reason mentions insufficient privileges) | The active key has the **Charging Manager** role, which does not authorize this command. | Generate and pair an **Owner** key in the dashboard. `key_role` of `/api/proxy/1/capabilities` shows the role of the active key. |

### BLE Device Limit (Maximum 3 Devices)

**Problem:** Intermittent connection failures, undefined loss of connections, or unreliable behavior with evcc.

**Solution:** Tesla vehicles only accept a **maximum of 3 BLE keys/devices simultaneously**. If you exceed this limit (e.g., multiple phones, smartwatches, and the proxy), you'll experience connection issues.

**Fix:** Close the Tesla app on mobile phones when not needed, especially if you're also wearing a smartwatch with the Tesla app. The proxy counts as one device, so limit other active BLE connections accordingly.

This is a Tesla vehicle constraint, not a limitation of TeslaBleHttpProxy.

### Sharing the Bluetooth adapter with other services

*(since 2.5.0)*

By default the proxy keeps the Bluetooth adapter for itself while it runs, so other Bluetooth services on the same host (for example a door lock using BlueZ) report "No Bluetooth adapters found". Set [`releaseAdapterWhenIdle=true`](docs/environment_variables.md#releaseadapterwhenidle) to hand the adapter back whenever no connection to the car is open, and a lower [`connectionTimeout`](docs/environment_variables.md#connectiontimeout) such as `10` to free it sooner after a command.

### Dashboard buttons return 403 Forbidden

*(since 2.5.0)*

The proxy rejects state-changing requests that a browser sends from another website, so a page you visit cannot change your keys or send commands to the car. If you open the dashboard through a reverse proxy over plain HTTP that rewrites the `Host` header, your own requests can look cross-site too. Set the [`trustedOrigins`](docs/environment_variables.md#trustedorigins) environment variable to the address you open in the browser, e.g. `trustedOrigins=http://nas.local:8080`. Over HTTPS this is not needed.

The same applies to custom web pages or browser tools that call the API with `POST` from another origin: they get `403` unless their origin is listed in `trustedOrigins`.

*(since 2.5.0-tb.4)*

A `GET` of `vehicle_data?wakeup=true` that comes from another website gets the same `403`, because it wakes the vehicle; reading data without `wakeup=true` is not affected. A web page of your own that needs the wake-up must have its origin in `trustedOrigins`.

The key management endpoints `/gen_keys` and `/remove_keys` accept `POST` only. Scripts that called them with `GET`, as older versions allowed, must switch to `POST`.
