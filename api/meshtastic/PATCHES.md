# Local patches to vendored protobufs

Upstream: meshtastic/protobufs @ 65c3d2893dae5685ac835695d998d217d541bf6d

- `meshtastic/admin.proto`: message `AS3935_config` renamed to `AS3935AdminConfig`. Go camel-cases it to the same identifier as `AS3935Config` in telemetry.proto. Message names are not on the wire, so this is wire-compatible.
