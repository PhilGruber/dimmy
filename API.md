# Dimmy HTTP API

**Example base URL** `http://localhost:8080`

When `user_password` is configured, authenticate with HTTP Basic using username `dimmy` and the configured password, or send a valid `dimmy_session` cookie. Missing or invalid credentials return `401`. Rate-limited requests return `429` with `Retry-After`.

Send JSON request bodies with `Content-Type: application/json`. Error bodies are generally plain text.

## `GET /api/status`

**200 OK** · A JSON object keyed by device name. `Triggers` and `Receivers` list the keys available for rules and commands. Fields vary by device type.

Example response (selected fields)

```json
{
  "Bedroom Lamp": {
    "Type": "light",
    "brightness": 35,
    "target": 35,
    "Triggers": ["brightness"],
    "Receivers": ["brightness", "duration"]
  }
}
```

## `POST /api/switch`

| Request field | Type | Meaning |
| --- | --- | --- |
| `device` | string | Configured device name or comma-separated names |
| `key` | string | Control key, such as `brightness` or `position` |
| `value` | string | Command value. Dimmable devices accept relative values such as `+10`. |
| `duration` | integer | Optional transition duration in seconds. Defaults to `0`. |

Example request to set a light to 35% over two seconds

```json
{"device":"Bedroom Lamp","key":"brightness","value":"35","duration":2}
```

Example request to set a blind’s position

```json
{"device":"Schlafzimmer-Rollo","key":"position","value":"52"}
```

**200 OK** · The response contains `data` set to `"Success"`, the parsed request in `input`, and a `message`. The command has been queued. **400 Bad Request** for invalid JSON or **413 Content Too Large** above 1 MiB.

## `GET /api/sensor-history/{device}/{sensor}`

| Path parameter | Type | Meaning |
| --- | --- | --- |
| `device` | string | URL-encoded device name |
| `sensor` | string | URL-encoded sensor key |

Example path `/api/sensor-history/Bedroom%20Climate/temperature`

**200 OK** · An array of stored readings, newest first. `Time` is an RFC 3339 timestamp and `Value` is a string. **500 Internal Server Error** if history cannot be read.

```json
[
  {"Time":"2026-12-02T18:04:00Z","Value":"21.4"},
  {"Time":"2026-12-02T18:03:00Z","Value":"21.3"}
]
```

## `PUT /api/rules`

**Replaces the entire persistent rule list.** Submit a JSON array containing all rules to keep. An empty array clears persistent rules. Scheduled single-use rules are handled separately.

| Request field | Type | Meaning |
| --- | --- | --- |
| `triggers[]` | object | A `device` and trigger `key` from status, with a `condition` |
| `triggers[].condition` | object | `operator` (`=`, `==`, `!=`, `<`, `<=`, `>`, `>=`), a `value` to compare, and optional `delay` in seconds |
| `triggers[].on_change` | boolean | Optional. At most one trigger per rule may set it to `true`. |
| `receivers[]` | object | A `device` and control `key` from status, a string `value`, and optional nonnegative `delay` in seconds |

Example request to schedule dimming five seconds after a changed temperature reading above 25

```json
[
  {
    "triggers": [
      {
        "device": "Bedroom Climate",
        "key": "temperature",
        "on_change": true,
        "condition": {"operator":">","value":25}
      }
    ],
    "receivers": [
      {"device":"Bedroom Lamp","key":"brightness","value":"35","delay":5}
    ]
  }
]
```

**200 OK** with `{"ok":true}`. **400 Bad Request** for invalid rules or **500 Internal Server Error** if saving fails.

## `DELETE /api/rules/single-use/{id}`

`id` is the scheduled rule UUID. The rules editor at `/rules/edit` exposes it in the Delete button’s `data-delete-single-use` attribute. This operation has no request body.

**204 No Content** if deleted. **404 Not Found** if the scheduled rule no longer exists.
