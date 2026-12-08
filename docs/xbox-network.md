# Xbox Network on an RK installation

## Current capability

The native Go access check exercises Microsoft device authorization, Xbox user-token exchange, retail XSTS and a read of the consenting user's profile. It verifies the returned profile XUID against the Xbox claim. The default mode runs locally and requests sign-in only. Full qualification additionally requests offline access and attempts one refresh. Credentials expire in memory. The command creates no connection or collection records. Store Link Refresh can independently build a Microsoft Store link from an explicit modern Product ID in an external game's source metadata.

The owner qualified the RK registration on Sanctuary. TitleHub returned HTTP 200 with 25 games, all with Title IDs and SCIDs. The response omitted pagination metadata. Achievement-title paging completed with 44 rows. One complete detail sample contained 93 achievements, 15 unlocked and 220 of 1,380 possible points. Two explicitly paired titles returned positive MinutesPlayed values. Overlap between the lists, retail rarity and French catalogue coverage remain unmeasured. These are device-qualifier observations. The backend requires its own isolated acceptance run.

## Backend and account lifecycle

Set `RK_XBOX_CLIENT_ID` to the owner's Microsoft public application ID to enable the River worker. The API issues a short-lived sign-in challenge for the authenticated RK user. A second challenge replaces the first. The client displays the returned URI and user code once, then polls the RK authorization endpoint. River polls Microsoft independently. Terminal authorization states include connected, cancelled, expired, failed and denied. Session status also supports starting and pending. Cancellation or disconnect invalidates in-flight results.

The additive migration `20261029000004_xbox_network` uses these boundaries:

| Storage | Identity and purpose |
| --- | --- |
| xbox_authorizations | One temporary session per RK user, unique challenge UUID, indexed due time. Only the encrypted device credential persists during polling. |
| xbox_accounts, xbox_connections | A stable account is unique by RK user and XUID. Each connection has an independent epoch, credential generation, encrypted refresh token and cached profile. Reconnecting to an existing XUID reuses its external title identities. |
| external_games, xbox_titles | One external record per account and Title ID in the Microsoft storefront. Source flags indicate activity and achievement-title discovery. A missing IGDB match remains null. Reported device families describe provider metadata. An explicit modern Product ID can feed the existing Store Link Refresh job. |
| xbox_sync_runs, xbox_run_titles | One active run per connection epoch. History records distinct title count, request count, per-service diagnostics and outcome. |
| xbox_sync_work, xbox_achievement_stage | The run, work kind and Title ID identify a checkpoint. Cursors, seen identities and staged achievements survive worker restarts. Only complete, validated achievement pages replace a published snapshot. |
| progress_observations, progress_manual_overrides | A single linked collection platform can receive the shared observation. Its existing manual values take precedence, including zero. Disconnect clears only that account's live projection and preserves its provider snapshots and manual edits. |

The RK AES-GCM encrypter protects persisted credentials. The connection row serializes Microsoft refresh exchanges. The worker commits a replacement refresh token before obtaining Xbox access. It checks the epoch, generation and account again before publishing provider results. Microsoft and Xbox access credentials stay in worker memory. If Microsoft revokes the grant, the connection reports `reauth_required`. A process failure between a remote rotation and its local commit can also require the owner to sign in again.

Independent five-second River schedules poll authorization sessions and advance sync batches. Each job kind allows one active instance, so an ongoing sync does not fill the queue or delay device polling behind another sync job. Initial consent schedules the first sync. A manual request coalesces with active work. `XBOX_SYNC_INTERVAL` defaults to 24h and `XBOX_SYNC_BATCH_SIZE` defaults to eight data requests per batch (range 1–32). Each batch refreshes credentials and verifies the retail profile. A five-minute lease permits recovery after worker loss. Rate limits defer requests using Retry-After up to one hour. Retriable service failures have at most three retries per item. Finished run history follows the configured sync-history retention. Each list has a safety ceiling of 512 pages and a seen-ID budget. Hitting a ceiling records partial coverage. A title absent from a later page keeps its external record. A missing minutes statistic keeps the last measurement and marks the latest status absent. A partially read achievement set keeps its previous published totals and item list, with the latest coverage status available separately.

## API for the phase F client

All paths below are relative to `/api/sync/xbox`. Use the existing RK authenticated session and the same origin and mutation protections as other sync endpoints. Responses carry `Cache-Control: no-store`. The client does not supply an XUID.

| Method and path | Response or effect |
| --- | --- |
| POST /authorization | 201 with id, verification_uri, user_code and expires_at. Keep the challenge out of telemetry and caches. |
| GET or DELETE /authorization/{id} | Read the caller's state object or cancel the challenge (204). |
| GET /connection | configured, connected, reauth_required and cached profile when available. |
| GET /profile | Cached gamertag, optional HTTPS avatar and global Gamerscore. Returns 404 before linking. |
| DELETE /connection | 204. Invalidates pending authorization, credentials and active synchronization. |
| POST /sync | 202 with scheduled status. Returns 404 without usable credentials. |
| GET /sync | Latest 20 runs of the current account, newest first. Includes running, complete, partial, failed or cancelled status, timestamps, distinct titles, data request count, pending work and service issues. |
| GET /titles, GET /titles/{title} | Title ID, matching and discovery fields, reported platforms, ownership, observed seconds, linked manual/effective hours, achievement counts, percentage, Gamerscore and observation times. Unknown metrics are null. |
| GET /titles/{title}/achievements | coverage, snapshot_available and items. Each item carries ID and SCID, name, permitted description, unlocked and secret flags, optional unlock date and rarity, and Gamerscore. A locked secret uses a generic label. |
| PUT /titles/{title}/platforms/{platform} | 204. Links the discovered title to the caller's existing Microsoft storefront collection-platform row by its RK row ID. Conflicting matches are rejected. |

Both lists support offset and limit, default 50 and maximum 100 items. The activity and achievement-title flags can both be true. Unknown commercial ownership is explicit. A collection entry can be created manually before the operator links it. Sync preserves that mapping and shares one measurement across the title's reported platforms. Xbox retail endpoints are unofficial and may change independently of Microsoft identity. Game Pass entitlements and commercial ownership need separate evidence.

## Isolated backend qualification

1. Build the application from the draft commit on a test host, using a local image tag. Configure a separate Compose project, empty PostgreSQL 18 volume, storage volume, private encryption key, HTTPS LAN hostname and unused port. Verify the resolved mounts and database address before starting it. See the [Dockge guide](RK-GAMING-MANAGER.md).
2. Sign in as an RK test user. Call POST /authorization, follow the returned Microsoft address in a private browser, then poll GET /authorization/{id} for connected. Inspect GET /profile and GET /sync. Wait for the first run to leave running. A partial TitleHub run is expected when paging metadata is missing.
3. Inspect the union through GET /titles and a complete detail snapshot through GET /titles/{title}/achievements. Compare a known title's seconds, rewards and unlock dates with the Xbox account. Link it to an existing test collection platform, set a manual zero, trigger another sync and check both manual and observed values.
4. Trigger a sync twice, disconnect during a subsequent run and reconnect with a different test account. Check that the old title details are inaccessible, the manual value survives and the new account has its own progress. A second RK user should receive 404 when requesting the first user's authorization or private title.
5. The collection JSON export/import contract carries linked game progress and manual values. Installation backups use PostgreSQL dumps and contain the Xbox account tables and encrypted credentials. Keep the matching encryption key separately. Restore into an isolated database with Xbox scheduling disabled before enabling outbound access. Restored refresh grants may require fresh consent. Retire the isolated project after qualification.

## Qualify an application registration

1. Register an application you control in Microsoft Entra with support for personal Microsoft accounts. Enable public-client flows for the device authorization experiment. Confirm any Xbox service or publisher requirements with Microsoft.
2. Run the following in a private interactive terminal using the public application ID. The CLI displays a one-time user code. On Windows or iOS, visit the Microsoft device sign-in page shown and confirm the application and account before consenting. Keep the terminal open. Device flow requires outbound HTTPS and has no inbound callback.
3. Record the stage and HTTP status of any refusal. On a persistent rate limit, stop and retry later. Expiry or refusal requires starting a new challenge. Successful verification establishes profile access only. Validate rights to read other titles, achievements and statistics separately.

```sh
RK_XBOX_CLIENT_ID='<your-public-application-id>' nexctl xbox-access-check
```

The command uses fixed HTTPS origins, the system trust store, bounded responses, timeouts and a redirect-denying HTTP client. It never writes tokens to the database, URLs or River. The displayed user code is short lived and should stay out of shared terminal captures.

## Sanctuary qualification evidence and B.2 changes

Sanctuary built B.1 in 10.5 seconds and passed all seven anonymous network checks on the direct route. The owner completed device consent at the returned Microsoft link. OAuth, refresh, Xbox user token, retail XSTS and profile identity passed. A replacement refresh token, gamertag, HTTPS avatar and global Gamerscore were observed.

The achievement-title list returned 44 rows. The detail sample contained 75 achievements, 15 unlocked and 60 locked, 15 unlock dates, 75 secret flags and 75 Gamerscore rewards. The observed rewards accounted for 220 earned points out of 1,200 possible points **in the sample**. Paging stopped early. Rarity was absent. The history probe returned HTTP 400. Playtime, platforms, product IDs and the French Store were untested in that run. Ownership and Game Pass entitlements require separate publisher access.

The CLI now displays the validated `verification_uri` paired with the current user code on stderr. It accepts the exact HTTPS paths `/link` and `/devicelogin` on microsoft.com and www.microsoft.com. A missing or unrecognized URI stops the flow before displaying the code. Microsoft returned `https://www.microsoft.com/link` on Sanctuary. Use the address printed for the current challenge.

The original history request sent GET to TitleHub with the verified decimal XUID, contract 2, XBL3.0 authorization, maxItems=25 and the decorations detail,scid. The public OpenXbox history provider defaults to achievement,image,scid. B.2 uses that set, requests JSON and supplies Accept-Language. It sends no title filter or initial cursor. The public client also identifies itself as XboxApp/UWA. RK uses its own registration and does not send those first-party identity headers. No authoritative retail contract or provider error code from the original 400 establishes which input caused it. A structured invalid-parameter or contract-version rejection gets its own diagnostic. An unrecognized 400 remains `bad_request_unspecified`. A 401/403 is recorded as denied. The retail service can still decline RK. [Public request implementation](https://github.com/OpenXbox/xbox-webapi-python/blob/672f34f256f18640d387147867950234fc2e140f/xbox/webapi/api/provider/titlehub/__init__.py)

B.2 requests up to 100 achievements per page and follows at most three pages per list. The report distinguishes completion, the qualification cap, repeated or malformed cursors, duplicate identities, inconsistent totals, missing paging metadata and HTTP 429. Duplicate rows count once. Missing paging metadata leaves coverage partial, including for a short TitleHub sample. HTTP 429 stops further service requests.

After a nonblocking history failure, the qualifier can use an explicit Title ID and serviceConfigId from the same achievement-title row for MinutesPlayed. It rejects ambiguous title/SCID pairs and probes at most two distinct titles across achievement details, statistics and Store checks. An explicit matching zero, a missing statistic and an invalid value have distinct outcomes. Known Xbox One and Series labels describe reported platforms. Optional rarity requires a valid percentage. A directly observed modern Product ID permits an anonymous French catalogue lookup and a separate HEAD on the localized Store link. The catalogue response must match the requested ID. A successful HEAD indicates reachability only. Missing IDs leave dependent probes untested. [Public response models](https://github.com/OpenXbox/xbox-webapi-python/blob/672f34f256f18640d387147867950234fc2e140f/xbox/webapi/api/provider/achievements/models.py)

## Dockge qualification and rollback

1. Save the current Compose configuration and image digest. Back up PostgreSQL and the encryption key separately using the [existing deployment guide](RK-GAMING-MANAGER.md). Restore the dump into an isolated PostgreSQL 18 instance as a rehearsal.
2. After approval, use a test stack with separate volumes, Caddy HTTPS and secure cookies. Apply the phase E migration on the isolated database. Capture the following baseline without reading credentials.

```sql
SELECT storefront, count(*) FROM external_games GROUP BY storefront ORDER BY storefront;
SELECT platform, count(*), count(trophies_at), count(playtime_seconds)
FROM playstation_progress_snapshots GROUP BY platform ORDER BY platform;
```

3. Run the profile access check with the owner's registration and confirm consent on Windows or iOS. Check that failed consent terminates, that no credentials appear in errors, and that Steam and PlayStation still sync on the copied database. Verify manual zero and return to automatic tracking on the reference games.
4. During backend qualification, check one Series and one Xbox One title, a title without time statistics and a Game Pass history entry. Verify explicit ownership evidence, achievement dates and hidden fields, score and duration, independent Store links, manual overrides, repeated sync, token rotation, disconnection mid-job and a switch to another account.
5. Roll back the application by restoring the previous image digest and recreating the app service with its existing encryption key and volumes. The production digest reported for the baseline is `sha256:a2ff8ef8cb9fb7309202cde70f02a4a0109d39f913359f31d7a1d16aac775fd7`. Check the digest actually running on the target stack before deployment.

## Register the operator's Microsoft application

1. Open the [Microsoft Entra admin center](https://entra.microsoft.com/), select your directory, then **Entra ID → App registrations → New registration**. The registration owner needs an Entra tenant and permission to register applications there. A personal Microsoft account can be the consenting Xbox player. A personal mailbox alone does not provision a directory or give its owner tenant administrator rights.
2. Name the application **RK Gaming Manager Qualification**. Under **Supported account types**, choose **Personal Microsoft accounts only**. Leave the redirect URI empty and register. Copy **Application (client) ID** from Overview. The qualifier uses the Microsoft consumers tenant.
3. In **Authentication → Advanced settings**, set **Allow public client flows** to **Yes**, then save. Use a public desktop/device client. The command needs outbound HTTPS, no client secret and no registered web callback. Caddy, LAN addresses and the browser on Windows or iOS can stay as configured.
4. Sign in with a personal Microsoft account that already has an Xbox profile. The short check requests delegated `XboxLive.signin`. The full check also requests `XboxLive.offline_access` to test one refresh in memory. Confirm the application name and requested access on Microsoft's consent page. Microsoft Graph application permissions, tenant-wide administrative consent and an ID token are unnecessary for these probes. Do not substitute another publisher's application ID if consent or XSTS fails.
5. The public-client protocol supports personal-account sign-in. Microsoft's Xbox website guide documents Xbox scopes for a different client flow. Retail issuance of those scopes for this particular public registration and each cross-title API is precisely what this experiment measures. Child-account settings, profile privacy, region, account enforcement and service-specific publisher restrictions may affect results. Publisher collections and Game Pass entitlements require separate provisioning. An independent developer cannot confer those rights through Entra consent.
6. The check creates no paid Azure resource and requests no paid SKU. Verify tenant creation eligibility, current Microsoft pricing and any publisher agreement with Microsoft. No universal price or retail Xbox API allowance was established.

Microsoft documents registration and device polling, including expiry and consent, in the [registration guide](https://learn.microsoft.com/en-us/entra/identity-platform/quickstart-register-app) and [device grant reference](https://learn.microsoft.com/en-us/entra/identity-platform/v2-oauth2-device-code). Xbox-specific sources and access boundaries are in the [audit](xbox-network-api-audit.md).

## Temporary qualification container

From the checked-out PR branch on a Docker build host, build for the architecture of the TrueNAS host. The image contains a static CLI and CA certificates and runs as an unprivileged user.

```sh
git switch feature/xbox-network-integration
git pull --ff-only origin feature/xbox-network-integration
sudo docker build -f deploy/docker/Dockerfile.xbox-access-check \
  --target qualifier -t rk-xbox-check:phase-b2 .
umask 077
sudo docker run --rm --read-only --log-driver none --cap-drop ALL \
  --security-opt no-new-privileges rk-xbox-check:phase-b2 \
  --diagnose-network > xbox-network.json
```

Read the JSON entries individually. The command can emit a complete report containing failed checks. Expect a populated trust store, DNS resolution and an HTTP response for each Microsoft endpoint. TCP and TLS probes connect directly to port 443. The two HTTPS probes use the qualifier's proxy-aware client and send HEAD requests. A network that requires a proxy can time out on both direct probes and still return HTTP 200 on the application route. A 405 also establishes HTTP reachability. Neither response grants Xbox access. Each network check has a five-second deadline inside a 35-second overall budget.

Run the full check in a private terminal on Sanctuary using the owner's public application ID:

```sh
umask 077
printf 'RK public application (client) ID: '
read -r RK_XBOX_CLIENT_ID
sudo docker run --rm --read-only --log-driver none --cap-drop ALL \
  --security-opt no-new-privileges \
  --env "RK_XBOX_CLIENT_ID=$RK_XBOX_CLIENT_ID" \
  rk-xbox-check:phase-b2 --full > xbox-report.json
```

On an accepted device challenge, the CLI displays the Microsoft device login address and a short-lived user code in the private terminal. Complete consent and wait for the JSON report. After a transport failure the OAuth entry contains a local diagnostic and dependent services remain NOT TESTED. Share only the two JSON files. Keep stderr and terminal captures private and omit Docker's TTY flag. The command mounts no volumes and exposes no port.

A host with a functioning Go module cache can also package the CLI without any package-manager network operations inside the build. On a trusted Linux build host with Go from go.mod, use the target architecture (here amd64):

```sh
xb_stage=$(mktemp -d)
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -o "$xb_stage/nexctl" ./cmd/nexctl
cp /etc/ssl/certs/ca-certificates.crt "$xb_stage/ca-certificates.crt"
docker build -f deploy/docker/Dockerfile.xbox-access-check --target qualifier-prebuilt \
  --build-context "binaries=$xb_stage" -t rk-xbox-check:phase-b2 .
rm "$xb_stage/nexctl" "$xb_stage/ca-certificates.crt"
rmdir "$xb_stage"
```

## Reading a full report

Each key represents a probe. PASS indicates a validated response or observed field. PARTIAL indicates incomplete coverage or mixed availability. DENIED records a refused grant or service request. UNAVAILABLE indicates a missing capability or data. NOT TESTED means a prerequisite, applicable row or second page was absent. ERROR covers transport or payload failures. RATE LIMITED records HTTP 429 and stops further probes. A service-specific 403 allows independent service checks after identity has been confirmed. A failed authentication chain stops all dependent reads.

The full check has a ten-minute deadline, HTTP timeouts of 20 seconds, at most 120 device polls, three pages per list, one sampled achievement title, two distinct statistics SCIDs and one French catalogue query and one anonymous HEAD of the French Xbox Store link. Repeated continuation tokens or unresolved coverage yield PARTIAL. The sampled score counts sum observed Gamerscore rewards. Use the parent list status when interpreting totals. Zero minutes and an absent statistic have separate results. An absent French catalogue product can indicate a delisting or a market mismatch. It cannot prove a worldwide withdrawal. Secret descriptions, title IDs, XUIDs, gamertags, dates, avatar URLs, continuation tokens and raw provider errors are excluded from the report. The commerce probes are explicitly unavailable without publisher access.

Illustrative excerpt with synthetic outcomes:

```json
{
  "identity": {"status":"PASS","http":200,"diagnostic":"profile matches XSTS identity"},
  "history": {"status":"DENIED","http":403,"diagnostic":"request failed or response invalid"},
  "statistics_1": {"status":"NOT TESTED"},
  "game_pass": {"status":"UNAVAILABLE","diagnostic":"publisher entitlement access is not configured"}
}
```

## Docker TLS investigation in Codex Cloud

The host fetched the Alpine 3.24 APK index over HTTPS with HTTP 200. BuildKit failed on both main and community indexes in the production runtime build. An Alpine-only reproducer failed even with the host CA bundle on the default container network. On the host network, Alpine reported an untrusted server certificate with its stock trust store. With the host network **and** the host's trusted CA bundle mounted read-only, `apk update` downloaded both indexes successfully. The container used a proxy on the default network. These controls localize the failure to the Cloud container's outbound network path and TLS trust environment. The observations do not identify which upstream proxy issued the certificate. No change to production images, HTTPS or package repositories is required for qualification. The offline packaging target avoids Alpine installation and module downloads inside Docker.

The separate source-only qualifier build reached Go module download, then the Cloud build network refused a connection to proxy.golang.org. Packaging the host-built static CLI with the prebuilt target succeeded. A local smoke run with no network or client ID returned an OAuth configuration error in JSON and left dependent services marked NOT TESTED.

## Phase B.1 transport findings

On Sanctuary, the owner obtained HTTP 200 on independent device-code POSTs with both the short and full scope sets and on the default Docker network with the full set. This verifies challenge acceptance for the owner’s registration. The original CLI discarded the underlying transport error before receiving an HTTP status. No category from that original run survives.

In Cloud, inspecting the old scratch layout showed mode 0444 on the CA file **and on its implicit parent directories**, including /etc. UID 10001 could traverse none of them. The diagnostic failed to resolve DNS or load system roots. Running the same image as UID 0 loaded the roots. Both targets now place the bundle directly at /ca-certificates.crt and set SSL_CERT_FILE to that path. Docker can supply its normal /etc/resolv.conf and hosts files. With UID 10001 and a read-only filesystem, the fixed prebuilt image loaded the trust store, resolved DNS and received HTTP 200 from both Microsoft endpoints through the Cloud proxy. The old directory permissions explain the reproduced Cloud failure. Confirmation on Sanctuary requires rebuilding and running the commands above.

The client uses the system trust pool, TLS 1.2 or newer, HTTP/2 negotiation, Go's environment proxy and redirect refusal. The report retains HTTP status when available. Diagnostic labels distinguish DNS, refused TCP, timeout, cancellation, missing roots, unknown authority, invalid certificates, failed TLS handshakes, proxy failures, refused redirects, HTTP framing errors and unclassified transport failures. Invalid JSON has its own diagnostic. Only recognized OAuth error codes are reported. URLs, proxy addresses, response bodies, raw errors and tokens are excluded.

For the B.1 source-target check in Cloud, the online module download exceeded the build deadline. The same Dockerfile compiled successfully using an Alpine Go builder supplied with a local Go module mirror. The source-built image used Alpine's CA bundle and reported `tls_unknown_authority` for the Cloud proxy. The prebuilt target used the trusted Cloud host bundle and reached both endpoints through that proxy. Direct outbound HTTPS was unavailable in these tests. No Microsoft account or device authorization was used.
