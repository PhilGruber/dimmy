# Dimmy API

## Connect

```bash
# Use your configured HTTP port. The example daemon config uses 8080.
DIMMY=http://localhost:8080

# When user_password is configured, curl prompts for it.
api() { curl --fail-with-body --silent --show-error --user dimmy "$@"; }

# With password protection disabled, use this helper instead.
# api() { curl --fail-with-body --silent --show-error "$@"; }

# Invalid credentials return 401. Rate-limited requests return 429 with Retry-After.
```

## `GET /api/status`

```bash
# List devices. The JSON object is keyed by device name.
# Inspect Triggers and Receivers for the field names used in rules and commands.
api "$DIMMY/api/status"
```

## `POST /api/switch`

```bash
# Set a light to 35% over two seconds. Send value as a string.
# Success means the command was queued.
api --json '{"device":"Bedroom Lamp","key":"brightness","value":"35","duration":2}' \
  "$DIMMY/api/switch"

# Increase the current brightness by 10 percentage points.
api --json '{"device":"Bedroom Lamp","key":"brightness","value":"+10"}' \
  "$DIMMY/api/switch"

# Set a generic blind's position using its configured control key.
api --json '{"device":"Schlafzimmer-Rollo","key":"position","value":"52"}' \
  "$DIMMY/api/switch"
```

## `GET /api/sensor-history/{device}/{sensor}`

```bash
# URL-encode the device and sensor path segments. Here %20 is a space.
# Returns stored readings newest first. Time is a timestamp and Value is a string.
# Example reading {"Time":"2026-12-02T18:04:00Z","Value":"21.4"}
api "$DIMMY/api/sensor-history/Bedroom%20Climate/temperature"
```

## `PUT /api/rules`

```bash
# Replaces the entire persistent rule list. Include every rule you want to keep.
# On a changed temperature reading above 25, set the light to 35% after 5 seconds.
# Use actual device names and keys from /api/status.
# Optional on_change can be true on one trigger per rule.
api --request PUT --json @- "$DIMMY/api/rules" <<'JSON'
[
  {
    "triggers": [
      {"device":"Bedroom Climate","key":"temperature","on_change":true,"condition":{"operator":">","value":25}}
    ],
    "receivers": [
      {"device":"Bedroom Lamp","key":"brightness","value":"35","delay":5}
    ]
  }
]
JSON
# Success returns {"ok":true}.
```

## `DELETE /api/rules/single-use/{id}`

```bash
# Use the scheduled rule ID from data-delete-single-use on its Delete button in /rules/edit.
# Returns 204 on deletion or 404 if the scheduled rule has already gone.
RULE_ID='0ebd820c-64e1-45bb-b5e8-66f9b26c2cea'
api --request DELETE "$DIMMY/api/rules/single-use/$RULE_ID"
```
