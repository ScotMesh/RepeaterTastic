# Real Meshtastic nodes

[← README](../README.md) · [Architecture](architecture.md) · [Hardware](hardware.md)

RepeaterTastic doesn't run Meshtastic nodes itself: the relay persona of every radio, and every
identity, runs as a radio-less `meshtasticd` (`Lora: Module: sim`) started by RepeaterTastic, driven
through the client API (the protocol the apps use). Their transmissions go out through a bridge to
RepeaterTastic's radio (a KISS modem or the `spi` driver), and everything the radio hears is fed
back to them, the way Meshtasticator connects simulated nodes. The one exception is a radio whose
driver is `meshtastic` (a board on stock Meshtastic firmware): the board itself is the relay, and
identities run on meshtasticd a hop behind it.

## Status

Works with any meshtasticd from 2.8.0 on, tested up to 2.8.4; use the newest, as Meshtastic has
withdrawn 2.8.0 (see [Configuration → `hosted`](configuration.md#hosted-meshtasticd)).
There's no fallback: an identity whose meshtasticd can't be started stays off air, retrying with
backoff, until it can. The top bar and `GET /api/v1/status` say why.

## Status in the top bar

The **meshtasticd** chip (top bar, and Configuration → meshtasticd) shows the worst state across
the site's radios:

| State | Chip | Meaning |
| --- | --- | --- |
| `ok` | green, "OK" | Every node is up |
| `starting` | blue, "starting" | Within the 90 s grace period after a (re)start |
| `warning` | amber, "N of M down" | One or more identities are down past the grace period |
| `error` | red, "meshtasticd not running" | The launcher can't run and nothing is up |
| `error` | red, "relay down" | A relay persona is down |

![The top bar with one of two nodes down](images/topbar-meshtasticd.png)

The chip also turns amber, "withdrawn version", when Meshtastic has pulled the meshtasticd you run,
and says "OK · update" when a newer one is out:

![Configuration → meshtasticd on a withdrawn version, with the newest one and how to update](images/config-meshtasticd-update.png)

Hovering the chip lists the problems; clicking it opens Configuration → meshtasticd, which shows the
same, the installed/Docker choice, the API port base, and a table of every instance (radio, port,
state, restarts, last error).

This page records what the firmware does, as measured, so the design rests on facts. The work is
tracked in the epic pull request, [ScotMesh/RepeaterTastic#5](https://github.com/ScotMesh/RepeaterTastic/pull/5).

## Keys and node numbers

- 2.8 takes its node number from its public key (crc32), as RepeaterTastic always has, so an
  identity keeps its number when its meshtasticd is given its key: `set_config security` with the
  private and public key.
- **The private key must be clamped** (X25519: `k[0] &= 248; k[31] &= 127; k[31] |= 64`). 2.8
  accepts an unclamped key, but replaces it with a new one at the next boot. Clamping doesn't change
  the public key.
- The node takes the new key (and number) straight away, inside the edit transaction: admin
  messages still addressed to the old number are then treated as another node's, and their
  answers go out over the radio. The key is therefore the last change before
  `commit_edit_settings`, whose answer may be lost.
- A fresh node generates its own key at first boot; RepeaterTastic replaces it on first connect,
  and doesn't let the node transmit until it holds the saved key.

- **A board's first region makes its keys** (2.8, boards without a key yet): the node number
  moves to the new key's at once, inside the same admin message. Answers go to the old number, now
  a stranger (`PKI_SEND_FAIL_PUBLIC_KEY` for anything after it), and a commit addressed to it
  never lands, so nothing is saved. RepeaterTastic sends a first region on its own, outside an edit
  transaction, then reconnects and pushes the rest to the new number.

## The client API (`internal/mtclient`)

- Stream framing `0x94 0xC3 len16 protobuf` on TCP and serial; console text between frames is
  skipped. The client sends 32 × `0xC3` before its first frame, as the Python client does.
- The `want_config` handshake mirrors my_info, metadata, the node database, channels, config and
  module config. A completion with another request's nonce is ignored.
- Admin to the node itself: `hop_limit` 0, `want_ack` for sets. A get request is acknowledged
  first and answered afterwards, so the client waits for the admin response itself.
- A client packet with `hop_limit` 0 is transmitted with hop limit 0: the client fills in the node's
  configured limit.
- The client reconnects by itself (backoff 1 s to 30 s) and re-runs the handshake after a reboot.
  `Reconnect()` refreshes the mirror after a change the node applies without rebooting.

Live tests against real meshtasticd containers:

```bash
cd tests/interop
UDP=0 MESHTASTICD_IMAGE=meshtastic/meshtasticd:alpha-debian ./run_meshtasticd.sh up 2
cd ../.. && RT_TEST_MESHTASTICD=127.0.0.1:4410,127.0.0.1:4411 go test ./internal/mtclient -run Live -v
```

## Measured on meshtasticd 2.7.26 and 2.8.0

| | 2.7.26 | 2.8.0 |
| --- | --- | --- |
| Handshake and admin over TCP | works | works |
| Node number | from `-h` hwid | crc32 of the public key (the owner id still shows the hwid) |
| PKI keys | generated when the region is first set | present from first boot |
| `set_config lora` (region) | reboots after 7 s | applied without a reboot |
| `set_owner` | reboots after 7 s | — |
| Channel text through the sim envelope | works, RSSI/SNR honoured | works, RSSI/SNR honoured |
| PKI DM out of an instance | handed to the client as a bare encrypted packet | `SIMULATOR_APP` envelope, `Compressed{UNKNOWN_APP, ciphertext}` |
| PKI DM into an instance | fails: ciphertext is taken as a port-0 payload | decrypted and delivered; ACK returned |
| Private memory per idle instance | about 3 MB (18 MB RSS, mostly the shared binary) | about 3 MB |

Consequences:

- **Hosted nodes need meshtasticd 2.8 or newer.** 2.7 can't take a PKI DM back in.
- **Provision in one edit transaction** (`begin_edit_settings` … `commit_edit_settings`) so a node
  reboots at most once.
- **Identities must not repeat:** a co-located `CLIENT` instance rebroadcasts every packet another
  instance sends, as a real client would. Hosted identities are `CLIENT_MUTE`, or `TRACKER`,
  `SENSOR` or `TAK_TRACKER` with rebroadcast mode `NONE` (the only roles 2.8 allows it for).
- **Drop frames addressed to node 0.** The firmware transmits the routing error for a failed
  client DM to `!00000000`.
- **An instance only decrypts a DM once it knows the sender's key,** so instances must hear each
  other's NodeInfo (the bridge's loopback) before DMs between them work.
- Memory is not the limit it was feared to be: a Pi Zero 2 W can host dozens of identities.

## What an instance hands the client

A transmission arrives as a `FromRadio.packet` whose `decoded.portnum` is `SIMULATOR_APP` and whose
payload is a `Compressed` message:

- **Channel packets:** `Compressed.portnum` is the real port and `Compressed.data` the plaintext
  payload. The outer `Data` keeps the other fields (`request_id`, `want_response`, `bitfield`, …),
  and the outer `MeshPacket.channel` is the channel *index*. The bridge re-encrypts with that
  channel's key.
- **PKI DMs** (and channel packets the instance couldn't decrypt): `Compressed.portnum` is
  `UNKNOWN_APP` and `Compressed.data` is the ciphertext.
- Header fields (`from`, `to`, `id`, `hop_limit`, `hop_start`, `want_ack`, `relay_node`,
  `next_hop`, `pki_encrypted`) are on the outer packet.

Injecting the same shape with `rx_rssi`, `rx_snr` and `rx_time` set makes the instance treat it as a
frame heard off air.

## Remote identities in the host

- An identity a hosted node stands for is a *remote* identity: `mesh.Identity` with a `mesh.Remote`
  and no private key. Its user and channels are mirrored from the node after every handshake.
- `mesh.Host` hands a remote identity's sends to its node (`from` 0, the node fills it in) and takes
  what the node delivers through `Host.RemoteReceived`: messages, ACK/NAK results, node DB updates,
  traceroute results and app clients. It never answers NodeInfo, position or admin requests for
  the node.
- App clients on a remote identity's port have admin messages forwarded to the node, and name and
  channel edits in the GUI are written to it.

## Airs

A hosted meshtasticd has no radio. RepeaterTastic gives it a mesh interface, an **air**
(`nodes.Air`): nodes join an air, and one rule holds on every air: nodes on the same air hear each
other at hop limit 0, so none of them repeats a frame that went out from the same place.

- **LoRa air** (`nodes.LoRaAir`), for a radio RepeaterTastic drives (a KISS modem or the `spi`
  driver): every frame the radio hears is injected into every joined node with its RSSI and SNR; a
  joined node's transmission becomes a frame on the host's transmit queue (channel-busy check, duty
  cycle, site turns); what the host transmits is played to the other joined nodes at hop 0. It
  brings no relay (`Relay()` is nil), so the host joins a hosted node with the configured relay
  role as the persona.
- Out of an envelope: PKI ciphertext goes out as it came; channel payloads are re-encrypted with
  the node's channel key, except a relay, which sends the ciphertext first heard.
- **Repeats:** SimRadio hands a repeat to the client as a copy of the packet it heard, so the
  envelope keeps that packet's RSSI and SNR. Every `SIMULATOR_APP` packet a node sends its client is
  a transmission; the bridge doesn't use RSSI or SNR to tell them apart.
- **Local direct messages** between nodes on one air are handed over directly, as a neighbour
  would hear them, unless `links.local_dm_over_rf` is on. They show in the packet log as local.
- **Keys between local nodes:** a node decrypts a DM only with the sender's key in its node DB.
  Nodes on one host may never have heard each other's NodeInfo, so on every connect the bridge adds
  every other identity as a verified contact (`add_contact`), and the node to the others.
- **Link traffic** (MQTT downlinks, UDP multicast) reaches hosted nodes too: the bridge plays each
  packet into them. Without `relay_mqtt` it arrives at hop limit 0 and without the via-MQTT mark
  (else a relay that ignores MQTT drops it before its identity sees it); with `relay_mqtt` it keeps
  its hop limit and mark, so the relay repeats it like any node. Hosted identities never ignore
  MQTT: they don't repeat anyway.
- **Same-mast packets** are played back with hop limit and hop start 0: zero hops (2.8 counts a
  modern packet with hop start 0 as zero hops), and nothing to repeat.
- **A board radio** (`nodes.BoardRadio`, driver `meshtastic`) is a board on stock Meshtastic
  firmware used as the radio. The same LoRa air runs on it, with the board as its relay
  (`LoRaAir.WithRelay`), and joined nodes are a hop behind it:
  - A frame the host sends goes to the board as an MQTT downlink (`MqttClientProxyMessage` with a
    `ServiceEnvelope`: the encrypted packet, the channel's MQTT id or `PKI`, and the sender as
    gateway). The board takes it as heard via MQTT and floods it onto LoRa with the hop limit one
    lower (checked on 2.8.0: `Rebroadcast msg`, `HopLim=2 hopStart=3`). It keeps `via_mqtt`, which
    is part of the LoRa header (`PACKET_FLAGS_VIA_MQTT_MASK`), so receivers see the packet as
    MQTT-borne and nodes with `ignore_mqtt` drop it. Stock firmware has no clean way round this: a
    client's packets are always sent as the board's own. A board on Wi-Fi or Ethernet takes mesh
    packets over UDP multicast without the flag; firmware built with
    `MESHTASTIC_ENABLE_FRAME_INJECTION` (off in official builds) takes a client frame as heard.
  - What the board hears comes back as uplinks and becomes received frames with its RSSI and SNR.
  - The board doesn't uplink what came from MQTT, and 2.8 resends a broadcast it never hears
    repeated (twice, 7.3 s apart) and then reports it failed. So when the board's role repeats,
    the driver plays each downlink back one hop lower, relayed by the board, as the sender would
    hear it.
  - The board needs `ignore_mqtt` off, the MQTT proxy with encryption and a private server
    address (else packets without the OK-to-MQTT flag aren't uplinked), and uplink and downlink on
    its channels (`BoardSettings`). The downlink is dropped for a channel id the board doesn't
    have.
  - A direct message for an identity isn't uplinked: 2.8.0 publishes only packets it decoded, or
    opaque ones (no channel with that hash); a DM for another node fails decoding and is only
    relayed. So identities behind a board can't receive DMs, nor the ACKs of their own.
  - The board takes a `PKI` downlink only when it knows both nodes: the recipient is added with
    `add_contact` (from the host's node DB) before the downlink.
  - Channels written to a board keep uplink and downlink on (`Node.PrepareChannel`).
  - meshtasticd hands proxy messages to whichever API client asks first: a second client on the
    board (an app over the network) takes some of them.

## Supervisor

- `nodes.Hosting` is a radio's `mesh.Hoster`: the host hands it every identity record as it is
  loaded, created or moved, and it starts a meshtasticd for each one (the persona on the radio's
  first port, identities on the next 99). A record that can't be started is kept and retried; the
  identity stays off air until it comes up.

- `nodes.StartHosted` writes the instance's `config.yaml` (`Lora: Module: sim`, no UDP, no MQTT),
  runs meshtasticd with `-c`, `-d`, `-h` and `-p`, and restarts it with backoff. The last 200 lines
  it printed are kept for the GUI.
- Launchers: `ExecLauncher` runs the installed program; `DockerLauncher` runs a meshtasticd image
  with the API published on 127.0.0.1 and the state directory mounted. Both report the version,
  which must be 2.8.0 or newer.
- On every handshake the host's settings are pushed to the node (one edit transaction), and the
  node's user, channels and node number are mirrored into its identity. A node that isn't up at
  start is stood in for by its saved state, or a placeholder that is swapped for the real node
  when it answers.
