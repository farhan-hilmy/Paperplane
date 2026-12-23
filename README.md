# Paperplane

Upload research work (papers, datasets, posters, software) to open research
repositories from one form. Paperplane uses each repository's official API.
It never scrapes or automates a website.

Version 1 supports **Zenodo** and uses the sandbox (`sandbox.zenodo.org`) by default.

## How it works

1. Fill in the form: primary repository, title, authors, description, upload type, license, keywords and one file.
2. Paperplane saves a **draft**: it creates the deposition, streams the file, then sets the metadata.
3. You check the draft as the repository stored it. Nothing is public yet.
4. You tick "I understand this is permanent" and click Publish.
5. The result page shows the record link and the DOI.

If a step fails after the draft is created, Paperplane deletes the half-made
draft so it does not stay in your account.

### One DOI per work

You choose one **primary** repository, which mints the DOI people cite.
Copies on other platforms will link back to that record (`isIdenticalTo`)
instead of minting their own DOI, so citations are not split.
`publish.Work.RelatedIdentifiers` carries that link, and the Zenodo mapping
already sends it. The form will use it once a second platform exists.

## Run it

Requires Go 1.26+.

```sh
go run ./cmd/paperplane
# open http://127.0.0.1:8080, then Accounts to connect Zenodo
```

On the **Accounts** page, paste a personal access token created at
<https://sandbox.zenodo.org/account/settings/applications/tokens/new/>
with the scopes `deposit:write` and `deposit:actions`. Paperplane checks the
token with Zenodo, shows the account it belongs to, and stores it encrypted.
Sandbox and production are separate sites with separate accounts and tokens.

Zenodo does not report a token's scopes, so they cannot be checked in
advance. If one is missing, the first upload fails with a message saying so.

All settings are optional; see [.env.example](.env.example).

| Variable | Default | |
|---|---|---|
| `ZENODO_BASE_URL` | `https://sandbox.zenodo.org` | Use `https://zenodo.org` for real records. |
| `PAPERPLANE_ALLOW_PRODUCTION` | unset | Must be `true` when the base URL is production Zenodo. |
| `ZENODO_TOKEN` | unset | Overrides the account connected on the Accounts page. |
| `PAPERPLANE_DATA_DIR` | user config folder + `Paperplane` | Holds `tokens.json` (and `secret.key`). |
| `PAPERPLANE_SECRET_KEY` | unset | Base64 of 32 bytes that encrypts stored tokens. Unset: a `secret.key` file is created. |
| `PAPERPLANE_ADDR` | `127.0.0.1:8080` | There is no login yet, so keep it on localhost. |
| `PAPERPLANE_MAX_UPLOAD_MB` | `500` | Largest file accepted. |

Variables already set in the environment take precedence over `.env`.

## Tests

```sh
go test ./...
```

The Zenodo tests run against a local fake of the deposition API, so they need
no token or network.

## Code layout

```
cmd/paperplane/            main: config, publishers, HTTP server
internal/publish/          platform-neutral model, Publisher interface, errors, validation
internal/platform/zenodo/  Zenodo client and metadata mapping
internal/web/              handlers, streamed upload parsing, templates, static files
internal/config/           environment and .env loading
internal/tokenstore/       encrypted token storage (AES-256-GCM) with env overrides
internal/secret/           token type that redacts itself in logs, fmt and JSON
```

### Adding a platform

1. Create `internal/platform/<name>/` with a type that implements `publish.Publisher`:
   `CreateDraft`, `UploadFile`, `SetMetadata`, `GetDraft`, `Publish`, `DiscardDraft`.
2. Map `publish.Work` to the platform's metadata, and return `*publish.APIError` for API failures
   (401/403 then count as `publish.ErrUnauthorized`).
3. If users connect it with a token, also implement `publish.Connectable`
   (`CredentialKey`, `TokenHelp`, `CheckToken`). The Accounts page picks it up.
4. Add it to the `publishers` list in `cmd/paperplane/main.go`.

The web layer only talks to the interface, so it needs no changes.

## Design notes

- **Streaming:** the browser's upload is read part by part and written to a
  temp file, never held in memory. That file is then streamed to Zenodo with
  a known `Content-Length`. The temp file is removed when the request ends.
- **Tokens:** a token is held in `secret.String`, which prints as `[REDACTED]`
  in logs, `fmt` and JSON. It is sent only to the configured Zenodo host;
  an upload URL on any other host is refused. Request logs record method,
  path, status and duration only.
- **Stored tokens:** each token is encrypted with AES-256-GCM, bound to its
  site (`zenodo@sandbox.zenodo.org`), so a sandbox token is never used against
  production. Without `PAPERPLANE_SECRET_KEY`, the key lives in `secret.key`
  next to `tokens.json`. That protects copies of the token file (backups,
  sync folders), not someone who can read your whole profile. Set
  `PAPERPLANE_SECRET_KEY` from a password manager for more.
- **Safety:** POST forms are protected against cross-site requests
  (`http.CrossOriginProtection`). Publishing needs an explicit confirmation.
  Production Zenodo needs `PAPERPLANE_ALLOW_PRODUCTION=true`.

## Roadmap

- OSF (projects, components, file storage), then Figshare and Harvard Dataverse
- OAuth login per platform instead of pasting a personal access token
- Upload history dashboard
- Batch uploads and new versions of existing records
