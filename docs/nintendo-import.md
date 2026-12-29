# Nintendo local activity import

All routes live under `/api/sync/nintendo` and use the RK session. No Nintendo account credentials or Nintendo network requests are involved. The fixtures in [testdata](../internal/services/nintendoimport/testdata) are examples of `nintendo.activity.v1`.

## Import

Use the same JSON envelope for `POST /preview` and `POST /confirm`. Send an object in `document` or the text of `games_csv` with optional `daily_csv`. Use a single profile per request. CSV files can use different delimiters (comma or semicolon). The request limit is 16 MiB and the activity limit is 5,000.

```json
{
  "document": {
    "schema_version": "nintendo.activity.v1",
    "profile_key": "personal",
    "activities": [
      {
        "activity_key": "metroid",
        "title": "Metroid Dread",
        "software_type": "game",
        "reported_platform": "Nintendo Switch",
        "cumulative": {
          "source_updated_on": "2021-10-18",
          "duration": {"precision": "exact", "minutes": 480}
        }
      }
    ]
  },
  "choices": {"metroid": {"include": true}}
}
```

Games default to included. A demo or system app requires explicit inclusion and stays activity-only. Choices are keyed by activity key. Adding `igdb_id` records a confirmed match. Adding `storefront` as well explicitly authorizes creating or using a library copy (`physical` or `nintendo-eshop` where supported). Never add this field on behalf of the user. An established link remains in effect on subsequent imports.

Preview reads current state without saving it. Confirm revalidates the input and calculates changes again under a per-user transaction lock. It can therefore return different counts after a concurrent import. A conflict with an established identity or link returns HTTP 409 and rolls back the batch. Invalid input returns 400. If the catalog is unavailable, activity-only imports still work.

Responses contain `profile_key`, `activities`, and `counts`. Counts for new, updated, unchanged, stale and conflict refer to observations. Excluded counts refer to activities. Missing counters mean zero. Each revision has a persistent state and an import outcome. A duplicate of a superseded revision is unchanged and remains superseded. Only a strictly newer, comparable source timestamp replaces the active value. A contradictory value with no reliable order is kept as a conflict. Omitted days and titles stay intact.

An exact cumulative duration can project onto the linked library copy. Manual hours, including zero, take precedence. Shared continuity groups and cross-console totals are blocked conservatively. Never sum daily and cumulative times. The preview reports current manual and effective hours. Read the confirmed result or refresh the history after a change. `metadata_pending` lists game IDs for which post-commit enrichment could not be queued.

## Read and match

- `GET /activities` returns the signed-in user's history, optionally filtered by `profile_key` and/or the collection copy's `platform_id`. Each revision includes its CSV and JSON provenance.
- `GET /candidates?platform=nintendo-switch&title=Metroid` searches IGDB. The platform is an RK slug. Results are compatible GameMetadata objects. Show alternatives and require a selection. The server verifies the chosen ID again before import.

## Persistence

Use the normal RK PostgreSQL backup. Migrations 20261029000008 through 20261029000010 follow the Xbox migrations. Downgrading removes Nintendo observations and matches, retaining collection copies and manual overrides. The original experimental database with overlapping migration numbers is outside this upgrade path.
