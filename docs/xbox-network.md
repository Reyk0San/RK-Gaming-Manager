# Xbox Network on an RK installation

## Current capability

The native Go access check exercises Microsoft device authorization, Xbox user-token exchange, retail XSTS and a read of the consenting user's profile. It verifies the returned profile XUID against the Xbox claim. It runs locally and requests sign-in only. Credentials expire in memory. The command creates no connection or collection records. Store Link Refresh can independently build a Microsoft Store link from an explicit modern Product ID in an external game's source metadata.

Cross-title access with an RK-controlled registration is pending. Library imports, automatic token rotation, River account sync, achievement snapshots, Gamerscore, playtime and Xbox frontend controls are pending implementation. Existing ownership models and progress overrides receive no Xbox writes in this revision. See the [API audit](xbox-network-api-audit.md).

## Qualify an application registration

1. Register an application you control in Microsoft Entra with support for personal Microsoft accounts. Enable public-client flows for the device authorization experiment. Confirm any Xbox service or publisher requirements with Microsoft.
2. Run the following in a private interactive terminal using the public application ID. The CLI displays a one-time user code. On Windows or iOS, visit the Microsoft device sign-in page shown and confirm the application and account before consenting. Keep the terminal open. Device flow requires outbound HTTPS and has no inbound callback.
3. Record the stage and HTTP status of any refusal. On a persistent rate limit, stop and retry later. Expiry or refusal requires starting a new challenge. Successful verification establishes profile access only. Validate rights to read other titles, achievements and statistics separately.

```sh
RK_XBOX_CLIENT_ID='<your-public-application-id>' nexctl xbox-access-check
```

The command uses fixed HTTPS origins, the system trust store, bounded responses, timeouts and a redirect-denying HTTP client. It never writes tokens to the database, URLs or River. The displayed user code is short lived and should stay out of shared terminal captures.

## Dockge qualification and rollback

1. Save the current Compose configuration and image digest. Back up PostgreSQL and the encryption key separately using the [existing deployment guide](RK-GAMING-MANAGER.md). Restore the dump into an isolated PostgreSQL 18 instance as a rehearsal.
2. After approval, use a test stack with separate volumes, Caddy HTTPS and secure cookies. This revision has no schema migration. Capture the following baseline without reading credentials.

```sql
SELECT storefront, count(*) FROM external_games GROUP BY storefront ORDER BY storefront;
SELECT platform, count(*), count(trophies_at), count(playtime_seconds)
FROM playstation_progress_snapshots GROUP BY platform ORDER BY platform;
```

3. Run the profile access check with the owner's registration and confirm consent on Windows or iOS. Check that failed consent terminates, that no credentials appear in errors, and that Steam and PlayStation still sync on the copied database. Verify manual zero and return to automatic tracking on the reference games.
4. Before approving a future collection importer, qualify one Series and one Xbox One title, a title without time statistics and a Game Pass history entry. Verify explicit ownership evidence, achievement dates and hidden fields, score and duration, independent Store links, manual overrides, repeated sync, token rotation, disconnection mid-job and a switch to another account. These checks require the collection importer.
5. Roll back the application by restoring the previous image digest and recreating the app service with its existing encryption key and volumes. The production digest reported for the baseline is `sha256:a2ff8ef8cb9fb7309202cde70f02a4a0109d39f913359f31d7a1d16aac775fd7`. Check the digest actually running on the target stack before deployment.
