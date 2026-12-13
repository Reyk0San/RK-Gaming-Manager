# Xbox Network on an RK installation

## Current capability

The native Go access check exercises Microsoft device authorization, Xbox user-token exchange, retail XSTS and a read of the consenting user's profile. It verifies the returned profile XUID against the Xbox claim. The default mode runs locally and requests sign-in only. Full qualification additionally requests offline access and attempts one refresh. Credentials expire in memory. The command creates no connection or collection records. Store Link Refresh can independently build a Microsoft Store link from an explicit modern Product ID in an external game's source metadata.

The owner qualified the RK registration on Sanctuary. TitleHub returned HTTP 200 with 25 games, all with Title IDs and SCIDs. The response omitted pagination metadata. Achievement-title paging completed with 44 rows. One complete detail sample contained 93 achievements, 15 unlocked and 220 of 1,380 possible points. Two explicitly paired titles returned positive MinutesPlayed values. These figures describe the device qualifier. The subsequent E.1 backend qualification is recorded below.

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
| progress_observations, progress_manual_overrides | A single linked collection platform with Xbox projection enabled can receive the shared observation. Its existing manual values take precedence, including zero. Disconnect clears only that account's live projection and preserves its provider snapshots and manual edits. |

The RK AES-GCM encrypter protects persisted credentials. The connection row serializes Microsoft refresh exchanges. The worker commits a replacement refresh token before obtaining Xbox access. It checks the epoch, generation and account again before publishing provider results. Microsoft and Xbox access credentials stay in worker memory. If Microsoft revokes the grant, the connection reports `reauth_required`. A process failure between a remote rotation and its local commit can also require the owner to sign in again.

Independent five-second River schedules poll authorization sessions and advance sync batches. Each job kind allows one active instance, so an ongoing sync does not fill the queue or delay device polling behind another sync job. Initial consent schedules the first sync. A manual request coalesces with active work. `XBOX_SYNC_INTERVAL` defaults to 24h and `XBOX_SYNC_BATCH_SIZE` defaults to eight work steps per batch (range 1–32). Each batch refreshes credentials and validates the retail XSTS identity. After a successful step in the same run, a profile validated within the first ten minutes of that run can be reused. A five-minute lease permits recovery after worker loss. Rate limits defer requests using Retry-After up to one hour. Retriable service failures have at most three retries per item. Finished run history follows the configured sync-history retention. Each list has a safety ceiling of 512 pages and a seen-ID budget. Hitting a ceiling records partial coverage. A title absent from a later page keeps its external record. A missing minutes statistic keeps the last measurement and marks the latest status absent. A partially read achievement set keeps its previous published totals and item list, with the latest coverage status available separately.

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

## E.1 results and E.2 acceptance on Sanctuary

On 8 December 2026 the operator tested commit `3e39c7e2314c70fb34635198b1a99a590076116e` on an isolated TrueNAS instance. The two discovery endpoints returned 25 activity titles and 44 achievement titles with 10 in common, giving 59 distinct Title IDs. There were 43 valid durations, 11 unavailable, five invalid, 44 complete achievement snapshots and 7,608 G at profile level. A normal run used 114 Xbox data requests, took approximately 70–76 seconds and ended with zero pending tasks. TitleHub omitted paging evidence. These counts describe the returned sample.

Back 4 Blood reported 67,020 seconds (18.62 h rounded), 15 of 93 achievements and 220 of 1,380 G. The operator verified repeat sync, an API override of zero and restoration, same-account reconnection and RK user isolation. The restored PostgreSQL dump matched counts and fingerprints of ten tables. A v2.1 library import under a different RK user transferred progress without Microsoft authorization. A second real Microsoft account, locked secret artwork, post-restore credential decryption and a complete application restore still require qualification. The disconnect test alone cannot establish the absence of every late write.

### Changes to the API contract

| Resource under `/api/sync/xbox` | E.2 behaviour |
| --- | --- |
| `GET /titles` | Offset/limit pagination; optional `category=game\|demo\|game_preview\|application\|unknown` and `review=probable\|ambiguous\|none`. Filtering precedes pagination. |
| Title rows | `raw_devices` retains reported labels. `reported_platforms` retains the normalized slugs used by existing clients. Type and demo/preview markers inform classification. Unknown labels remain available for review. Each Title ID has its own row. |
| `PUT /titles/{title}/match` | Send `{"igdb_id":123}` using an ID in the caller's current candidate list. A successful response is 204. A stale, foreign or conflicting choice returns 404. Approval associates the shared game identity. Collection membership requires its own action. |
| `PUT /titles/{title}/platforms/{platform}` | The optional body `{"sync_from_source":true}` enables projection immediately on an existing Microsoft Store row; `false` pauses subsequent projection. Omitting the field preserves the row setting. Disabling retains the last projection, manual overrides and Xbox snapshots. The title response exposes the setting for a uniquely linked platform, otherwise null. |
| `GET /sync` | The historical `status` and `issues` fields remain. `execution` describes running, finished, stopped, cancelled or reauthorization. Older runs can report unknown. Normal settlement freezes `summary` before deleting work rows. It includes discovery coverage, new/existing, matched/unmatched (ambiguous is a subset), minutes and achievement counters. `requests` counts Xbox data attempts, excluding local matching, IGDB, authentication and profile calls. `recoverable_errors` counts transient Xbox errors; `summary.non_retryable_http_errors` counts work items ending with a non-retryable HTTP client error. Earlier or interrupted runs can have a null summary. |
| Achievement items | Optional `image_url`, `rarity_category` and `rarity` come from the detail payload. Missing artwork uses the client's generic icon. Only a public HTTPS Icon on an allowlisted Xbox image host is exposed. Locked secrets always receive a generic name and omit description and art. No separate locked/unlocked artwork is assumed. |
| `store_url` | Null until a usable Store link exists. Refresh checks an explicit Product ID in the anonymous French catalogue, then builds a localized Xbox URL. Conflicting reported Product IDs suppress further automatic resolution. Refresh preserves a populated Microsoft link even in force mode. A catalogue hit identifies the product; it grants no entitlement. |

The persisted `sync_from_source` field historically records whether a collection platform was acquired via a storefront sync. Steam and PSN workers use the separate Go write flag of the same name to write observations; explicit user edits write overrides. Xbox E originally projected every uniquely linked row regardless of its stored flag. E.2 uses that stored flag as explicit permission for Xbox projection on both scheduled and manually requested syncs. Linking alone leaves a manually created row disabled. Existing false rows need explicit opt-in. The library export carries measurements and overrides. A fresh import creates no Xbox consent or active projection.

The move-to-library form dropped zero with a positive-only check, the add wizard with a truthiness check, and the shared numeric input converted an empty field to zero. The game detail now submits a platform-only playtime mutation. An empty field cannot save in that editor. Only the restore action clears an override. The edit form, API serializer and query invalidation preserve zero. The older Sanctuary browser interaction was not captured, so its exact failing path still requires a repeat on the new build.

### Match evidence and observation quality

The matcher uses the local IGDB catalogue and the configured IGDB search client. It keeps edition, remake, remaster, demo and preview words during normalization. An exact normalized title or reported alias and a compatible Xbox One (49), Xbox Series (169) or Windows (6) platform qualify an identity for review. Applications, unknown types and unsupported devices alone produce no proposal. Distinct compatible identities are ambiguous. A unique candidate is probable. Automatic association requires coverage of all normalized platforms and either an independently manually confirmed matching Product ID on the same account, or an exact canonical name and matching explicit release year in a non-saturated live search. An alias alone requires review. Cached searches expire after seven days or a change to the matching inputs. Existing associations survive refresh. A release year requires an explicit release date. Xbox activity and achievement timestamps never supply one.

MinutesPlayed accepts a whole numeric value or integer string. The `minutes_diagnostic` field identifies zero as `observed_zero`. The existing `minutes_status` field keeps the broader `observed` and `invalid` values. A missing statistic, unavailable value, malformed shape, conversion failure, negative value, overflow, conflicting values and identity mismatch have distinct safe diagnostics. HTTP and transport failures retain their own codes. A failed or missing measurement leaves the prior seconds and timestamp intact. The original five invalid payloads were unavailable for retrospective diagnosis. Compare their new per-title status privately without exporting XUIDs, raw payloads, headers or tokens.

On identical synthetic XSTS/profile responses the first identity check makes three Xbox HTTP requests; a qualifying subsequent batch makes two. Both exchange fresh tokens and validate the claimed account. Refresh rotation, generation checks, persisted paging and Retry-After remain in the sync path. This removes one profile request from eligible batches. It does not predict a reduction in the 114 data requests observed on Sanctuary.

### Operator checks and rollback

1. Stop writes in the isolated stack. Save the running image digest, Compose configuration, storage snapshot and encryption key separately. With the existing Compose project selected, take a private PostgreSQL custom dump via `docker compose exec -T db pg_dump -U rk -Fc rk > pre-e2.dump`. Inspect its inventory with `pg_restore -l pre-e2.dump`. Restore into a fresh isolated database before upgrading.
2. Start the isolated candidate with the same key. Check both migrations and compare Xbox title IDs, Steam and PSN observations and manual values against the baseline. Enable Xbox scheduling only on the test stack. Check two consecutive runs, partial paging, request counts and the five per-title time diagnostics.
3. On the reference title, enter zero on the game detail page, reload, sync, then restore automatic tracking. Compare source, timestamps and seconds. Repeat with Steam and PSN. Exercise projection off/on, review an ambiguous title, compare Windows and console editions and verify the collection count after approval.
4. Verify a locked secret, a known French product, persistent throttling and disconnect during a batch. If a second consenting Microsoft account is available, check switching accounts and switching back. Restore into an isolated copy with workers stopped first; verify decryption and application reads there. Avoid concurrent refresh rotation using the same restored consent in two instances.
5. For rollback, stop candidate workers and restore the saved application digest. Migration 05 adds Xbox diagnostics only. Its down script removes E.2 candidate and run diagnostics. For an exact pre-upgrade state restore the verified pre-E.2 dump **and matching storage and key** to separate volumes, then switch the test stack. Keep the candidate volumes until verification completes. A database restore cannot reverse Microsoft refresh-token rotation; reconnect if required.
6. Before enabling the phase F interface, qualify the new routes, zero entry, duration diagnostics, review thresholds, secret fallback and real request counts on Sanctuary. Record any unavailable account-switch, token restore or Store coverage separately. Commerce and Game Pass rights require additional Microsoft access.

Library JSON remains `nexorious-library` version 2.1. New progress timestamps use `observed_at`. Import also accepts historical `ObservedAt`; private source identifiers are ignored. Manual and observed layers retain independent null and zero values.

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

## E.3 enrichment and isolated qualification

The E.2 operator recovered 59 distinct Title IDs, 44 complete achievement snapshots and 3,103 of 3,103 expected achievements. There were 469 secret achievements, 393 locked, 43 usable playtimes and 16 unavailable playtimes. The run saw no invalid durations, no images or rarity, no Store links, two manually approved IGDB links and 48 initially probable matches. The worker finished in about 77 seconds after 114 Xbox data requests. No work was pending and the final two runs recorded no non-recoverable HTTP error. The implementation counted missing TitleHub paging evidence as a failed task in E.2.

### API changes

| Resource | E.3 fields and behaviour |
| --- | --- |
| `GET /titles/{title}/achievements` | `metadata_diagnostics.media` and `metadata_diagnostics.rarity` aggregate results from the last published snapshot. Media outcomes include absent, accepted, rejected, unrecognized and withheld. A failed detail read may indicate endpoint unavailability independently from an older snapshot. E.2 snapshot items can report unmeasured. Use the existing coverage and timestamps to assess freshness. |
| Title details and lists | `platform_conflict` records conflicting evidence, `reported_platforms` contains normalized provider device families, `raw_devices` lists provider values and `collection_platform` identifies the unique linked platform. `store_diagnostic` and `store_checked_at` explain the availability of the French link. |
| Match candidates | Each candidate exposes normalized title or exact/alias evidence, platform coverage, release-year agreement, an available IGDB product type and corroborated Product ID evidence when available. Matches covering more reported platforms sort ahead of narrower alternatives when identity evidence is otherwise equal. Grounded remains a review case when both the PC-only and cross-platform entries match. A detected platform contradiction blocks auto-association. |
| Title dates | `playtime_at` and `achievements_at` record collection times. `last_attempt_at` records the latest progress attempt, including unsuccessful attempts. `projected_at` records the last application to the linked collection row. `manual_updated_at` records the manual layer timestamp when it contains a playtime override. Library playtime `observed_at` and JSON 2.1 use the validated playtime collection time; an achievements-only projection uses the achievement collection time. Reactivation updates the projection time. Steam and PlayStation retain their timestamp behaviour. |
| `GET /sync` | `summary.failed_tasks` excludes unknown coverage, unavailable prerequisites and partial responses, each counted separately. Existing incomplete snapshots and `status: partial` remain visible. `catalog_requests` counts calls separately from Xbox data requests. |

### Qualification on rk-xbox-test

1. Save a custom PostgreSQL dump and a separate copy of the encryption key and storage, as in the E.2 procedure. Verify a restore before updating the isolated Dockge stack. Build a local image for the reviewed commit and use the test stack's own ports, volumes and existing RK Entra registration.
2. Run `nexctl xbox-access-check --full` with that public application ID configured as `RK_XBOX_CLIENT_ID`. Complete the one-time challenge in a private terminal. The command performs bounded read probes and handles temporary consent in memory. Keep the challenge on stderr private. Redirect **stdout only** to a private report file to retain aggregate media, rarity and Store diagnostics.
3. Compare a fresh full worker run to E.2. Check that unknown TitleHub paging remains partial while `coverage_unknown_tasks` records the issue. Verify the per-title diagnostics for a title with no Product ID, an available or unverified French product and the reported Gears, Ori and Dolphin variants. Check that Xbox and PC variants have separate Title IDs. Inspect existing manually approved mappings before and after the sync.
4. Compare a locked secret and a regular achievement in the paginated results. Inspect `metadata_diagnostics` before deciding whether the provider supplied media or rarity. For an eligible linked platform, pause projection, collect a known playtime, reactivate and verify that the collection `observed_at` equals `playtime_at`. Verify manual zero and explicit restoration as well.
5. The E.3 migration adds nullable diagnostics and projection timestamps. Existing observations retain their stored collection fields until the next eligible projection repairs the timestamp. The migration backfills Xbox One from existing Durango evidence. The down script removes E.3 columns and retains normalized platform evidence and existing Store links. Stop the worker and restore the pre-upgrade dump with the old image, storage and key if the rollback must restore the exact E.2 state. Reauthorize if remote refresh rotation invalidated the backed-up credential.

See the [retail payload audit](xbox-network-api-audit.md#e3-audit-of-the-qualified-retail-payloads) for fields and limits.

## E.3.1 qualification on TrueNAS SCALE

The operator qualified E.3 at `0c32b79e8f28e48b1ca6d586b7414f734abd4abd`. Both runs had 59 titles, 44 complete snapshots, 3,103 achievement entries, 43 usable playtimes and 16 unavailable. There were 393 locked secrets, 48 probable IGDB matches, two manual associations, nine titles without candidates and two platform conflicts. Xbox data requests remained 114 per run. The first run took 147 seconds and the second 77. There were no failed tasks, pending tasks or definitive/recoverable HTTP errors. TitleHub coverage remained unknown. The operator saw 3,103 rejected media entries, no rarity fields and no Store catalogue request. The latter follows from 57 missing Product IDs and two platform conflicts in the E.3 decision path.

### Build and collect the E.3.1 evidence

1. Save the exact E.3 image digest, Compose configuration, storage and verified PostgreSQL dump for `rk-xbox-test`. Use the test stack and an operator-owned Microsoft registration. From the reviewed repository root build both local images.

   ```sh
   docker build -t rk-gaming-manager:e3.1 .
   docker build -f deploy/docker/Dockerfile.xbox-access-check --target qualifier -t rk-xbox-check:e3.1 .
   ```

2. Complete Device Flow in a private terminal. Set the public test registration ID in the terminal environment and pass it by name. Redirect only stdout to a private file. The report keeps the selected Title ID and one-time challenge out of the JSON. Use the actual Title ID reported for DOOM Eternal in the test stack.

   ```sh
   umask 077
   docker run --rm -i --read-only --cap-drop ALL --security-opt no-new-privileges \
     -e RK_XBOX_CLIENT_ID rk-xbox-check:e3.1 --full --title-id 210179407 > back-4-blood.json
   docker run --rm -i --read-only --cap-drop ALL --security-opt no-new-privileges \
     -e RK_XBOX_CLIENT_ID rk-xbox-check:e3.1 --full --title-id "${doom_eternal_title_id}" > doom-eternal.json
   ```

3. Inspect the achievement report counts for host, scheme, query-key names, type, rejection reason, accepted and withheld. Inspect `metadata_diagnostics.media_reasons` on the title after a completed E.3.1 snapshot. If there are still rejections, retain the aggregate labels for the next review. Verify masked name, description and illustration of a locked secret. Verify that rarity remains unknown when the field is absent. The public catalogue probe and fixture tests are independent of this authenticated validation.
4. Run two syncs and compare the five reference games. Inspect `store_diagnostic`, `store_checked_at` and `catalog_requests` for direct, corroborated, ambiguous and unavailable outcomes. Missing external references, invalid identities, edition conflicts and platform conflicts remain unresolved. Negative checks reuse the stored result for seven days from the same evidence key. An IGDB lookup error is retried after one hour. Repeated links and unchanged eligible evidence do not cause repeated catalogue requests during the cache window. Already verified links are retained. The limiter continues to honor Microsoft 429 responses.
5. Verify the Grounded manual mapping, the two platform conflicts, separate Battlefield 6 and Dead Cells Title IDs, and review-only Ori suggestions. On Back 4 Blood check the observed and projected dates, suspension, immediate reactivation, manual zero and restoration. The E.3 observations were 67,020 seconds or 18.62 h, 15/93 achievements and 220/1380 Gamerscore. Treat later account measurements as live values.
6. E.3.1 requires no schema migration. To roll back, stop the test stack's application and workers and restore the pinned E.3 image. The database, credentials and snapshots remain readable by E.3. E.3.1-added JSON diagnostics may remain until a snapshot is replaced. Restore the verified pre-upgrade dump, storage snapshot and original key when an exact replay of the prior state is required. If the restored refresh grant has since rotated remotely, reconnect through Device Flow on the isolated stack.

[Audit and evidence hierarchy](xbox-network-api-audit.md#e31-observed-limits-and-evidence)

## E.3.2 acceptance on Sanctuary

E.3.1 observed 59 distinct Xbox titles, 44 complete snapshots, 3,103 achievements, 393 locked secrets, 76 unlocked secrets and no secret leak. The operator measured 43 playable durations and 16 unavailable durations. Four syncs produced no duplicate title IDs, invalid duration, failed task or HTTP error. Each used 114 Xbox requests and generally took 72–78 seconds. History coverage remained unknown.

The additive migration `20261029000007_xbox_manual_match` stores the approved IGDB ID on the Xbox account/title row independently of the shared metadata cache. Existing rows labelled manual with a surviving resolved reference are backfilled. The orphan cleanup preserves metadata used by those approvals. An already lost decision cannot be inferred. `matched_igdb_id` remains the user's recorded decision if the metadata reference disappears. `match_diagnostic` reports `manual_metadata_missing`, `manual_reference_conflict` or `manual_history_missing` where applicable. These are account-scoped details.

1. On the isolated `rk-xbox-test` stack, record the E.3.1 image digest and back up PostgreSQL, storage and the corresponding encryption key. Rehearse the restore. Build the candidate and the qualificateur locally from the reviewed checkout.

   ```sh
   docker build -t rk-gaming-manager:e3.2 .
   docker build -f deploy/docker/Dockerfile.xbox-access-check --target qualifier -t rk-xbox-check:e3.2 .
   ```

2. Use the existing test registration's public client ID in `RK_XBOX_CLIENT_ID`. Complete private consent in the terminal. Redirect stdout only. The aggregate JSON does not contain Device Flow codes, image-key values, signed URLs or embedded destinations.

   ```sh
   umask 077
   docker run --rm -i --read-only --cap-drop ALL --security-opt no-new-privileges \
     -e RK_XBOX_CLIENT_ID rk-xbox-check:e3.2 --full --title-id 210179407 > back-4-blood-e32.json
   docker run --rm -i --read-only --cap-drop ALL --security-opt no-new-privileges \
     -e RK_XBOX_CLIENT_ID rk-xbox-check:e3.2 --full --title-id 331135949 > doom-eternal-e32.json
   ```

3. Compare the nested type, encoding, rejection reasons, accepted and withheld counters. Verify that accepted URLs resolve to images on the allowlisted host. If a distinct shape remains rejected, retain only the structural diagnostics for the next review. API responses for locked secrets must omit the illustration, protected name/description and unlock date. Rarity remains unknown when Xbox omits it.
4. Verify the Grounded decision from the user's saved confirmation or a backup before repairing a lost association. When IGDB 125624 is still in the reviewed candidate set for the same Xbox account and title, the operator can explicitly approve it through `PUT /api/sync/xbox/titles/2105342780/match` with `{"igdb_id":125624}` using the ordinary authenticated API flow. Wait for fresh candidates if the previous list expired. Test Grounded, Back 4 Blood and Forza after sync, scheduled cleanup and application restart. Check that Battlefield 6 and Dead Cells still have distinct Title IDs per platform. Compare the manual zero, collection/projection dates and restoration on Back 4 Blood.
5. For Forza, inspect the new Store diagnostic after the legacy negative cache entry is rechecked. A link is acceptable only if the product, the exact Xbox Title ID, French base-game availability and platform evidence agree. Confirm the next sync reuses the result and preserves existing links. Review Ori's probable candidate and the two platform conflicts. Keep TitleHub reported as partial when paging coverage is unknown.
6. For rollback, stop candidate application and worker processes before restoring the pinned E.3.1 image. The down migration removes the durable ID and index. Surviving shared metadata references remain. A decision whose *only* copy is the new durable column would be lost under that down migration. Keep a verified post-upgrade backup before attempting schema reversal. Restore the verified pre-upgrade dump with its matching storage and encryption key for an exact rollback. A refresh grant rotated remotely may require private reauthorization.

The phase F decision depends on confirming protected secret media and manual-match durability in the isolated account. Store fallback may remain explicitly unavailable when evidence is incomplete. Missing rarity and the unresolved Dolphin classification can remain documented limitations. [E.3.2 evidence and diagnostics](xbox-network-api-audit.md#e32-investigation)

## F.1 account connection on Sanctuary

E.3.2 at `f3022a52318c83947d4e54bc448a4ceef8d722e9` was qualified on the isolated stack. The operator recorded 59 unique Xbox Title IDs and 59 distinct external identities, 44 complete snapshots, 3,103 achievements and 1,849 images. All 30 sampled images loaded in the browser. The manual matches for Forza Horizon 5, Back 4 Blood and Grounded survived synchronization, restart and the scheduled game cleanup. The operator observed one verified FR Store link, two platform conflicts, 43 measured playtimes and 16 unavailable playtimes. The final run made 114 Xbox reads and finished with unknown history coverage and no processing error.

### Connection and security

Open **Sync → Xbox Network** in the authenticated app. A disconnected account offers **Connect Xbox Network**. A revoked or unusable grant offers **Reauthenticate Xbox Network**. Both use the same Microsoft Device Code Flow. Copy the temporary code and open the verification link in a new tab. The browser only accepts the same four exact HTTPS destinations as the backend, under `microsoft.com` or `www.microsoft.com`, with path `/link` or `/devicelogin`. The app uses the server-returned link and opens it with `noopener noreferrer`. The application, rather than the browser, exchanges Microsoft and Xbox credentials. If the integration is disabled, an administrator configures the public application ID through `RK_XBOX_CLIENT_ID`.

The client uses the existing same-origin cookie-authenticated API with no-store requests. The temporary code and session data exist only in component memory. Status reads run one at a time every five seconds because the authorization response has no polling interval. Temporary errors back off to 10, 20 and then 30 seconds. A terminal result or the reported expiry stops polling and removes the code. Leaving the route aborts browser requests and timers. The backend may complete an authorization already in progress. Returning to Sync shows the account state and a fresh authorization can replace a pending one. Explicit cancellation uses the authorization DELETE endpoint and reconciles completion races against the backend.

Profile data comes from the same **GET /connection** response as the connection state. This avoids combining an old profile with a newly linked account. Reauthorization and disconnection reset the signed-in user's Xbox cache and invalidate collection data. A failed account read preserves the last verified state in the current view and provides retry. An unavailable avatar uses a local icon. A missing Gamerscore is displayed as unavailable and zero is displayed as zero. Existing UI text uses English and the application currently has no translation framework.

**Disconnect** requires confirmation. Xbox syncing stops, live Xbox progress projections are removed, and games and manual edits stay in the collection. Historical Xbox observations are retained under the former Xbox account and become available again when that account reconnects.

### Isolated deployment and rollback

1. Keep the existing `rk-gaming-manager:e3.2` image and record its digest. Back up PostgreSQL `rk-xbox-test-db`, storage and private configuration for the Dockge stack `rk-xbox-test`. Its test directories live under `/mnt/FlashPool/AppData/RK-Gaming-Manager-Test`. Restore a copy to verify the backup while the original test volumes remain intact.
2. Build the ordinary app image from the reviewed checkout. For a frontend-only local build use the pinned lockfile, then `npm run build` in `ui/frontend`. Build the combined image at the repository root with `docker build -t rk-gaming-manager:f1 .`. F.1 uses the E.3.2 database schema. Point only `rk-xbox-test-app` at the candidate image.
3. Visit the isolated HTTPS site at `https://192.168.17.105:8444` using its configured trusted certificate. Check the not-configured and disconnected states, then complete private consent from Sync in desktop and mobile layouts. Check the code copy and verification link, denial, expiry and explicit cancellation, and navigate away during a pending authorization to confirm that the backend can still complete it.
4. Verify the Gamertag, available avatar and Gamerscore. Test reauthorization and verify the profile belongs to the newly linked account if switching accounts. Open the disconnection confirmation, cancel it once, then confirm and verify that the profile disappears, sync stops and manual values remain. Reconnect and verify that existing account history is available only for the corresponding account. Keep Microsoft codes and credentials out of captures.
5. For rollback, stop the test application and workers and restore the pinned E.3.2 image in Dockge. Restart against the same test volumes and private configuration. No schema reversal is required for F.1. Use the verified backups for an exact rollback of test state. Microsoft token rotation can require new consent after restoring an older database.

The account card covers F.1. F.2 adds title review and import. The detailed Xbox achievements and progress views are later phases.

## F.2 discovery, review and collection import

Open **Sync → Xbox Network → Discover Xbox titles**. The counters cover the active account's entire detected catalog. Search, platform, category, IGDB state, collection link, conflict and sort are applied on the server before pagination. Filters and page are kept in the URL. Discovery distinguishes a measured zero from a missing observation and reports partial or unknown coverage. An Xbox activity record establishes neither purchase nor Game Pass status.

A confirmed match is a durable manual decision or a resolved high-confidence match. Probable and ambiguous candidates need explicit confirmation. Review shows the source evidence, platform information, game type, year and artwork when those fields exist. Older cached candidates may lack cover or edition metadata. Manual IGDB search uses the existing games search. The backend retrieves the selected identity from IGDB and checks for platform overlap, a compatible product type and a current account epoch. A different persisted identity cannot be replaced from Discovery. Each Xbox Title ID retains its own observations even if another Title ID resolves to the same IGDB game. App records and titles with no compatible reported platform cannot be matched and imported through manual search.

An import requires a confirmed IGDB match and a reported Windows PC, Xbox One or Xbox Series X|S platform supported by that IGDB entry. A known platform conflict blocks import. When several compatible platforms are available, the user chooses one. An existing Microsoft Store platform is shown as a link option and retains its ownership. The collection model treats absent ownership as owned in existing views, so a new platform requires an explicit supported ownership status. This requirement also applies to previews and demos. Their category remains visible in the confirmation. The option to project Xbox progress starts off for an unlinked title. The user can set it explicitly, and existing linked titles show their current preference. Turning it off stops future projections under the existing sync rules. The collection service preserves status, notes, rating, manual overrides including zero and other platforms and sources. Repeating the same import and preference returns an ignored result. A conflicting link rolls back the transaction. The Xbox account, title, collection game and platform are all resolved from authenticated user data.

Page selection and individual selection are explicit. The client keeps up to 50 titles in memory and submits one transaction per title, sequentially. Results identify imported, linked, ignored and failed titles. A retry in the open confirmation submits failed titles only. A network interruption can leave an operation committed on the server, in which case a replay with the same selection returns ignored. An existing platform already linked to a different Xbox Title ID is unavailable to the new title. Legacy titles linked to several platforms require separate collection-side cleanup before the Discovery UI can project them to one destination.

### API changes

All paths below are under `/api/sync/xbox`. Responses use `Cache-Control: no-store`. The client never supplies the owner or XUID.

| Endpoint | Contract |
|---|---|
| `GET /discovery` | Returns `connection`, `epoch` for a connected account, `coverage`, global `counts`, `filtered` total and the current `titles` slice. Supports `search`, `platform`, `category`, `match` (`confirmed`, `probable`, `ambiguous`, `none`), `linked` and `conflict` (`yes`, `no`), `sort` (`name`, `playtime`, `achievements`), `offset` and `limit` (maximum 100). The UI requests 24 rows at a time. Unavailable metrics sort after measured values. |
| `GET /titles`, `GET /titles/{title}` | Existing contracts add matched name and cover, collection membership and link flags, existing and compatible target platforms, and `verified_store_url`. Discovery only exposes a Store link for current FR verification evidence. Historical Store fields remain available in the legacy title views. |
| `PUT /titles/{title}/match` | Accepts `igdb_id` as before. Discovery supplies the displayed `epoch`. Set `manual: true` to validate an explicitly searched IGDB identity. Without manual mode, the ID must belong to the current stored candidate set. |
| `POST /titles/{title}/import` | Requires `epoch`, `igdb_id`, platform slug and explicit Boolean `sync_from_source`. Include `ownership_status` for a new platform. Returns `outcome` (`imported`, `linked`, `ignored`) and `platform_id`. Reuses the transactional linking and projection logic of `PUT /titles/{title}/platforms/{platform}`. |

Invalid selections return 400, unavailable resources return 404, stale connections or conflicting selections return 409, and provider or service outages return a generic 503. Reauthorization makes an already-open import or match confirmation stale. Refresh Discovery to review the newly active account. The epoch is an opaque connection revision, with no credential or provider identity in it.

### Epoch and generation audit

Each successful Device Flow authorization creates a new UUID epoch at generation 1, including reauthorizing the same Microsoft XUID. Accounts are keyed by RK user and XUID, so two RK users who authorize the same XUID have separate account IDs and observations. A batch claims one connection and serializes refresh token rotation with an epoch-and-generation row lock. Successful refresh advances the generation in that epoch and persists a returned replacement refresh token. The access token stays in memory. Worker writes after provider calls require the same epoch, the exact new generation, the same internal account and a present refresh credential. A late response cannot write a snapshot or project progress under another epoch. Disconnect drops the active connection, removes only its live projections and cancels its run. History and manual decisions are retained on the former internal account.

The F.1 Sanctuary operator simulated reauthentication by setting the encrypted refresh field to SQL NULL. This was a controlled local state change. No Microsoft revocation was observed. Generation 23 belonged to the old epoch. Generation 13 belonged to a new epoch that had already advanced through refreshes, so the decrease is valid. In the PostgreSQL 18 regression tests a worker with an intentionally higher old generation pauses during a mocked Xbox network response. The test reauthorizes the same XUID, changes XUID, or disconnects and reconnects. It compares credential rows, title snapshots and live observations before and after releasing the response. HTTP tests separately cover two RK users with the same XUID, including attempts to read titles, confirm matches and import as the other user.

### Sanctuary qualification and rollback

1. Use the existing isolated `rk-xbox-test` stack and trusted HTTPS endpoint. Record the pinned F.1 image and verify a PostgreSQL backup restored in a separate database. Keep the matching encryption key and configuration private and retain the current storage backup. Build the candidate image locally from the reviewed checkout. Point only the test stack at it. F.2 uses the F.1 schema.
2. Before importing, compare the account counts to the F.1 operator baseline. Two distinct RK users and accounts authorized the same XUID, with 59 distinct titles on each account. Those 118 rows are expected. Verify that the owning account retains the matches for Forza Horizon 5 `2030093255 → 141503`, Back 4 Blood `210179407 → 116200`, Grounded `2105342780 → 125624`. Verify Battlefield 6 and Dead Cells PC/console Title IDs show separate rows, Gears and Switch Ori retain their conflict indications, Grounded 2 Game Preview and the Tony Hawk demo have separate categories, and Dolphin displays only the category reported by the provider evidence.
3. Check Discovery on desktop and a phone-sized viewport. Exercise search, sort, the filters, pagination, candidate review and manual IGDB search. Compare absent playtime with a measured zero. Check that the French Store link appears only for a verified current product.
4. Link a detected game to an existing Microsoft Store platform with manual zero, notes and ownership. Try with projection enabled and disabled. Import one additional confirmed title and repeat the same confirmation. Import a small explicitly selected batch, record per-title outcomes, then retry only a failed title. Verify the collection, the observation sources and both test users separately.
5. On the isolated stack, check same-account reauthorization and account switch in the F.1 UI. Retained history and manual decisions should reappear only for their account. Preserve the test report and avoid collecting codes and credentials.
6. For rollback, stop the test application and workers and restore the pinned F.1 image against the same schema. F.2 collection entries and links are ordinary application data and survive an image rollback. To restore the exact pre-test state, restore the verified pre-F.2 backup to a separate database and point F.1 at it with the matching key. Reauthorize if the restored encrypted refresh token no longer works.

The F.2 automated qualification uses synthetic account and title fixtures. Microsoft consent, IGDB provider responses and the deployed Dockge stack require the operator qualification above.

### Frontend dependency audit

A read-only audit of the existing lockfile on 2026-12-10 reported 93 vulnerable packages or affected dependents (13 critical, 68 high, 7 moderate, 5 low). With `--omit=dev`, npm reported 44 (1 critical, 43 high). The 49 entries removed by that flag are development-only by dependency classification; build and CI processes remain exposed to the applicable advisories. The production set includes Seroval through TanStack Router, the Tiptap and ProseMirror editor chain, and Zod. Those entries are in browser dependencies. Exploitability depends on whether the app reaches the affected deserialization, editor or schema operations with untrusted input. The advisory report alone does not establish that reachability. Vite dev-server and Windows editor-spawn advisories apply to development paths, and lint and test dependencies are outside the deployed application runtime.

ProseMirror View 1.42.3, Tiptap 3.30.5 and Zod 4.6.6 are same-major candidate floors from the advisory ranges. Seroval needs a version outside all cited ranges (above 1.6.7) and a compatible TanStack Router dependency set. npm did not report an automatic fix for the affected direct production roots. Verify availability and the lockfile resolution of compatible updates together in a dependency PR. A major upgrade is only needed if a supported patched line cannot be resolved with the current dependency majors. Treat the unresolved critical production-chain advisory as a publication blocker pending remediation or a documented reachability assessment. The lockfile and dependency constraints remain unchanged in F.2.

## F.2.1 platform compatibility on existing collections

The Sanctuary operator deployed F.2 on the isolated stack and verified title discovery, filters, sorting, pagination and IGDB confirmation. Back 4 Blood appeared as **Confirmed manually** and **In your collection**, but its unlinked Xbox One Microsoft Store entry had no **Link** action. The database stored IGDB platform IDs as `169,48,6,167,49` in the existing `games.igdb_platform_ids` text column. The F.2 eligibility query only accepted a JSON array, so it discarded the Xbox One ID 49. Grounded and Forza Horizon 5 used JSON and did not hit that read restriction.

### Storage and compatibility

| Path | Historical behavior and F.2.1 contract |
|---|---|
| IGDB game creation | `GamesHandler.metadataToGame`, used by the IGDB import endpoint, historically joined platform IDs into CSV. It now writes a JSON array through the shared encoder. |
| IGDB metadata refresh and library import | The refresh worker and the import pipeline's metadata builder already wrote JSON numeric arrays. They now call the same encoder. Library export and historical JSON interchange carry the IGDB game ID and user platform records. They do not serialize the raw catalog text. The presence of CSV alone cannot establish how the Sanctuary row was created. |
| Xbox matching | Local candidate lookup accepts both historical CSV and JSON. Xbox confirmation uses the canonical JSON encoder for new catalog rows and preserves existing catalog entries and durable matches. |
| Steam and PlayStation | Storefront progress uses collection platform and source records. Sync's IGDB search hints come from platform reference IDs via `platformresolution.IGDBPlatformIDsForExternalGame`. These paths do not parse the catalog text. |
| Xbox title, Discovery and Import | All three use the same compatibility calculation. Import reruns it inside the transaction after acquiring the existing account and title locks. |

Numeric platform IDs are stored as a JSON array in the existing text column. Missing data is written as SQL NULL. Historical CSV remains readable. The decoder accepts whitespace around values, removes duplicates and normalizes to sorted positive signed 32-bit integers. It rejects the whole value if any element is malformed or out of range. A bad row therefore cannot authorize a link or cause the entire Discovery response to fail. Eligibility still requires a confirmed IGDB match, a reported compatible Xbox platform and an available collection target. When no target can be offered, `import_diagnostic` reports the reason, including absent or malformed metadata, provider conflict, incompatible platform, a platform linked to another Title ID, a pending match or multiple existing links.

The Back 4 Blood regression fixture is expected to return this eligibility before the first link.

```json
{
  "in_collection": true,
  "collection_linked": false,
  "existing_platforms": ["xbox-one"],
  "import_platforms": ["xbox-one"]
}
```

### Sanctuary verification and rollback

1. Keep the current isolated F.2 image and record its digest. Verify a PostgreSQL backup to a separate database and keep the matching encryption key and private configuration. Keep the Back 4 Blood CSV and collection row intact for the regression.
2. Build the reviewed F.2.1 commit locally and point only `rk-xbox-test` at it using the existing trusted HTTPS endpoint. F.2.1 uses the F.2 schema. Read Discovery and the title endpoint for `210179407`; the response should match the eligibility above and the UI should show **Link**.
3. Before linking, check Owned, In Progress, the existing notes and rating, and the explicit zero hours. In the link dialog select the existing Microsoft Store Xbox One platform and enable **Sync Xbox progress to this platform**. Verify there is one platform row, the source snapshot reports 67,020 seconds and 15/93 achievements with 220/1380 Gamerscore, and effective playtime remains zero. Repeat the request and verify it is ignored. Disable projection, confirm zero still takes precedence, then explicitly clear the manual value and verify the last projected measurement of 18.62 hours is restored.
4. Check the other test user's unlinked platform and the historical account's existing active link. Review that the Steam and PlayStation associations are still present where they existed. Verify both RK users sharing the same XUID retain distinct account histories. Resume the remaining F.2 import qualification only after the F.2.1 regression passes.
5. For rollback, stop the test application and workers and restore the pinned F.2 image against the same schema. F.2 will again omit CSV-backed link options. An image rollback keeps completed collection links and manual edits. Use the verified backup in a separate database for an exact restoration if needed.

The automated tests use PostgreSQL 18 and synthetic accounts. They exercise historical CSV, current JSON, missing and malformed data, existing links and a mixed-format batch. Sanctuary acceptance remains manual. The F.2 Seroval/TanStack Router production advisory remains a publication blocker pending remediation or a documented reachability assessment.

## F.2.2 IGDB catalog enrichment

The Xbox matcher creates a small catalog record so a confirmed IGDB ID can be linked immediately. Suggested matches used the candidate title, platform IDs and available cover. Manual search validated the IGDB identity and platform and also stored the release date when available. Both paths inserted only when the catalog record did not already exist. Xbox collection import created or linked the platform and projected progress, but neither operation queued the shared metadata worker. Existing minimal records such as Grounded therefore stayed unchanged during import. A record created through manual search, such as Wolfenstein, could still lack most of its metadata.

Supported confirmation and import requests now request catalog enrichment after their transaction succeeds when the game lacks a slug, description or local cover. This includes idempotent imports that return an existing link. A fully populated historical record with a local cover, such as Back 4 Blood, skips automatic enrichment. The catalog is shared by IGDB ID. River collapses jobs for the same ID across users and storefronts, including completed jobs retained for roughly 24 hours. Xbox uses the existing low-concurrency metadata queue and shared IGDB request limiter. The IGDB client honors `Retry-After` on HTTP 429. If the main metadata request still fails, the worker retries with River backoff up to the existing attempt limit. Job insertion happens after commit. If the queue is temporarily unavailable, the import and progress stay saved and the request can be repeated or repaired directly.

The shared worker fetches description, the primary genre supported by the catalog, developer, publisher, release date, ratings, slug, platforms, game modes, themes and perspectives. It uses the existing IGDB time-to-beat endpoint for HLTB values when available. Its failure leaves any HLTB values intact and allows other metadata to be saved. The shared cover downloader reuses the existing local cache. If a cover cannot be downloaded, the worker keeps the existing URL or uses the supplied IGDB URL when no cover was previously set. Discovery candidates reuse a local catalog cover where available. Provider calls and cover downloads occur before the catalog update and outside a database transaction. Successful metadata writes update `last_updated` and preserve existing fields omitted from a partial response. The Xbox mapping, collection, personal data and observations are never written by the enrichment worker. Both IGDB platform storage formats from F.2.1 remain readable.

A manual match still validates the selected IGDB game during confirmation. The queued enrichment performs a fresh metadata read and attempts the optional time-to-beat request and local cover cache. The existing administrative metadata refresh remains available independently of the immediate job's deduplication window.

### Repair an existing Xbox title

In Discovery, choose **Refresh game metadata** on an incomplete confirmed title. The equivalent request is `POST /api/sync/xbox/titles/{title}/metadata` with `{"epoch":"<current Xbox connection epoch>"}`. The authenticated user must have the title and its confirmed match in the active connection. The request accepts no arbitrary IGDB ID. A 202 response acknowledges the scheduling request, including an already active or recently completed job. Refresh Discovery after the worker finishes. An IGDB or queue outage can delay catalog enrichment without affecting Xbox progress.

### Sanctuary verification and rollback

1. Keep the pinned F.2.1 image and verify a restorable PostgreSQL backup with the matching private configuration. Build F.2.2 locally and point only `rk-xbox-test` at it. F.2.2 has no database migration.
2. On Grounded (`2105342780 → 125624`), use **Refresh game metadata** on the existing Xbox Series X|S entry. Verify the shared row gains the fields IGDB provides, advances `last_updated` and uses the local cover when downloadable. Verify Subscription, the 60.9 h observation, 1/45 achievements and 50/3300 Gamerscore. Any existing manual value, including zero, still takes precedence.
3. On Wolfenstein: The New Order (`1677025209 → 2031`), use the same action without importing or confirming the match again. Check available metadata and cover. If IGDB omits a field or HLTB is unavailable, previously saved values should remain. Check Back 4 Blood still links from its CSV-backed catalog record and keeps its local cover.
4. Repeat a confirmation or import and check that work for the same IGDB ID is deduplicated. Verify catalogue updates become visible to both accounts while collection data, Title IDs and Xbox snapshots remain account-scoped.
5. For rollback, let F.2.2 `metadata_fetch` jobs on the `metadata_refresh` queue finish before stopping the test application and workers. F.2.1 workers can replace fields with NULL from a partial response. Restore the pinned F.2.1 image on the existing schema. For an immediate rollback during an outage, or to recover the exact prior state, restore the verified pre-F.2.2 backup to a separate database and point F.2.1 at it.

The Seroval/TanStack Router production advisory remains a publication blocker pending remediation or a documented reachability assessment.

## F.3 achievements and Gamerscore in the collection

A linked Microsoft Store platform shows the shared Achievements panel used by Steam and PlayStation. Xbox uses green indicators, a separate per-game Gamerscore summary, the Xbox achievement observation date and the collection sync setting. Manual overrides and effective collection counters, including zero, are shown separately when an override exists. They do not determine the individual achievement list.

### API and snapshot behavior

`GET /api/user-games/{id}/platforms/{platform_id}/xbox-progress` resolves the signed-in user's owned platform, its external association and the active account in one read. It never accepts a provider account or Title ID from the browser. Xbox One, Xbox Series X|S and Windows PC links may point to different Title IDs even for one IGDB game. A different or disconnected account cannot read their previous observations until the original account reconnects.

The response carries `available`, `historical`, `observed_at`, nullable summary counters and Gamerscore, `sync_from_source`, manual and effective collection counts, and a paginated list. `status` accepts `all`, `unlocked`, `locked` and `secret`. `q` searches the visible name and description. `sort` accepts `provider`, `name`, `date`, `gamerscore` and `rarity`. Missing sort values come last. Ties use snapshot order. The service applies filters to the complete saved snapshot before using `offset` and `limit` (maximum 100). Responses use `Cache-Control: no-store`.

New complete snapshots retain Xbox's pagination order. Earlier snapshots retain their existing deterministic order until an Xbox sync replaces them. Partial or unavailable refreshes retain the prior complete snapshot and mark it historical in the collection. Its date remains the actual achievement observation date. With no complete snapshot the panel displays Unavailable without manufacturing counters. The title-level endpoint remains usable by Discovery and diagnostic clients.

Game Gamerscore is calculated only from complete observations. Unlocked and total scores are nullable independently because a reward can be absent. Zero earned with zero unlocked is valid. Older snapshots can contain an ambiguous zero produced when the provider reward was absent. The collection view treats such legacy per-achievement zeros as unknown until an explicit zero is captured by a newer sync. Profile Gamerscore is separate.

The read API redacts locked secret names, descriptions, images, dates and rarity before filtering or returning them. Only an observed public Gamerscore reward may appear on a locked secret. Unlocked secret achievements retain their badge and available details. Icon URLs are revalidated with the E.3.2 rules. Grid and List share lazy-loaded icons with stable dimensions and a trophy fallback. The numeric rarity sort appears only when the snapshot has visible measured rarity. Preferences are stored separately for Xbox. Pagination keeps keyboard focus during page loads. The game header uses icon-only actions at tablet widths to fit alongside the sidebar.

### Sanctuary test build, qualification and rollback

1. Build the reviewed commit with `docker build -t rk-gaming-manager:f3 .` and validate the isolated Dockge configuration with `docker compose -f deploy/docker/compose.rk.yml config --quiet` and the test stack's existing environment. Keep the pinned F.2.2 image and a verified pre-F.3 PostgreSQL backup. F.3 uses the same schema.
2. On the isolated stack, check Back 4 Blood Xbox One (15/93, 220/1380 G), both Dead Cells associations (PC 10/115, 120/2430 G and Xbox One 7/115, 80/2430 G), Forza Horizon 5 Xbox One (3/164, 30/3000 G) and Wolfenstein PC (4/50, 50/1000 G). These are historical reference values. Compare with the current observation if a new sync changed them.
3. Check Helldivers 2 Windows PC for Unavailable. Use a confirmed linked copy of DOOM Eternal if available to inspect locked and unlocked secrets and accepted Xbox icons. Verify the app keeps protected text and URLs out of both the response and DOM, and that rejected or broken artwork shows the fallback.
4. Verify search, all four filters, the supported sorts and pagination. Switch between Grid and List. Check keyboard focus, touch targets, light and dark themes and widths of 320, 390, 464, 768 and 1440 px. Compare the observation timestamp before and after a partial refresh.
5. Check a manual zero, explicit removal of the override, sync disabled, two RK users who share an XUID, and the same user switching Xbox accounts. Reconnect the original account and compare the retained snapshot. Recheck Steam, PlayStation, and Xbox Discovery and imports.
6. Stop the isolated app and workers and restore the pinned F.2.2 image against the same schema for rollback. To restore the exact pre-F.3 snapshot ordering and metadata, restore the verified backup to a separate database. A subsequent complete sync from the pinned version can also rebuild snapshots using its original ordering.

### Open limitations and security register

- F.2-03. Discovery special-character search normalization remains open.
- F.2-04. Addressed in the collection and its progress statistics by F.4.
- F.2-05. Addressed by the opt-in Xbox status suggestion in F.4.
- F.2-06. Inconsistent HLTB values still require investigation.
- SEC-01. On 2026-12-11, npm audit reported 56 affected entries (2 critical) and 30 with `--omit=dev` (1 critical). The prior audit reported 93 and 44 with the same lockfile. Seroval/TanStack Router remains a publication blocker pending remediation or a documented reachability assessment.

The automated runs use synthetic fixtures and do not qualify the live Xbox endpoints or Sanctuary.

## F.4 playtime, manual overrides and status suggestions

The collection detail and editor show effective playtime, the latest stored Xbox playtime, the manual value when present, and whether collection projection is enabled. The last measurement, manual progress update and last projection have separate labels. The existing manual row has one shared update timestamp for all three override fields. Playtime appears in hours and minutes across the collection. Stored seconds and decimal hours keep their original precision.

Games and collection statistics expose `playtime_total` with nullable `hours` and a `partial` flag. Each platform association contributes its effective value at most once. A measured or manual zero contributes to measured coverage. With some unknown associations the UI displays the sum of known hours and marks it partial. With no known association it displays Unavailable. Existing numeric `hours_played` and `total_hours_played` fields remain available to older clients. Collection averages are unavailable when coverage is partial.

Platform responses add `achievement_progress` with observed and manual counts and timestamps. The existing effective counts remain on the platform itself. `playtime` adds `manual_updated_at`, `projected_at` and `historical`. For linked Xbox associations, provider measurements are loaded from the exact title of the active account. A failed refresh can retain a historical observation. When projection is paused, an already projected value can differ from the latest stored observation. Disconnecting or switching accounts hides observations from the previous account.

Edit or restore hours, unlocked achievements and total achievements independently. Saving sends the existing platform PUT fields and the corresponding `clear_*_override` flags. A blank draft never clears a saved override. Counts must be non-negative integers, and an edit that would make effective unlocked exceed effective total is rejected. An explicit restore uses the last available measurement for that field, even when automatic projection is paused. It can update that field's collection projection without a provider request or changing the sync setting. A missing measurement restores to unavailable. No action changes the source snapshot, individual achievements, images, dates or Gamerscore. F.3-01 is resolved for the collection editor.

A linked Xbox game at Not Started can suggest In Progress when Xbox supplies positive playtime or unlocked achievements. Accepting uses the existing game PUT with `play_status` and optional `if_updated_at` from the displayed game version. A concurrent modification yields HTTP 409. Ignoring remembers the choice for that game in the current browser tab. Xbox progress does not automatically change status. The status model has no Completionist value, so F.4 does not infer a different existing status from all achievements being unlocked.

### Isolated TrueNAS SCALE qualification and rollback

1. Save a verified PostgreSQL backup and keep the previous F.3 image pinned by tag or digest. Build the reviewed F.4 commit locally with `docker build -t rk-gaming-manager:f4 .`. Set `RK_IMAGE` to that local image in the isolated Dockge stack and run `docker compose -f deploy/docker/compose.rk.yml config --quiet` before starting it with test data.
2. On Back 4 Blood Xbox One, confirm 18.62 h renders as 18 h 37 min and compare the current provider values with the historical 15/93 and 220/1380 G. Set both manual hours and unlocked achievements to zero. Reload and restart the isolated stack, then sync. Restore the two fields independently and verify the snapshot, Gamerscore and source timestamps.
3. Check both Dead Cells associations independently. Historical references are 15.4 h and 10/115 on Windows PC, 4.08 h and 7/115 on Xbox One. Edit one association, verify the other, and check partial aggregate coverage when an association has no measurement.
4. Check HELLDIVERS 2 Windows PC for Unavailable without a suggestion. Check Grounded Xbox Series X|S for In Progress suggested while the saved status remains Not Started. Ignore in one tab and explicitly accept in a fresh tab. Confirm a manually chosen status survives a subsequent Xbox sync.
5. Test pausing and reactivating projection, a failed refresh with historical playtime, disconnecting, reconnecting and changing accounts. Confirm a user sharing the same XUID under another account sees only their own collection. Recheck Steam and PlayStation and the F.3 achievements Grid/List, filters and pagination.
6. Roll back by stopping the isolated application and workers and restarting the pinned F.3 image against the same schema. F.4 has no database migration. The existing override fields survive rollback and remain readable through the F.3 API. For an exact pre-test data rollback, restore the verified backup to a separate database and point the isolated stack at it.

F.2-03 (Discovery search normalization), F.2-06 (HLTB values) and SEC-01 remain open. The production dependency audit must be reviewed separately from functional qualification.
