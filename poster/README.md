# Poster API

Go HTTP API for researching a topic, writing a post, and generating an image.

## Run locally

Set `OPENAI_API_KEY`, `SERPAPI_API_KEY`, `OIDC_ISSUER`, and `OIDC_AUDIENCE` in
the environment or a local `.env` file, then run:

```sh
go run .
```

The API listens on port `8080` by default. Set `PORT` to change it.
`OIDC_ISSUER` should be `https://auth.lpspriv.com/realms/lps-api` and
`OIDC_AUDIENCE` should be `poster-api`. Keycloak must issue that audience in
access tokens used to call this API.

The API uses the shared `github.com/lpspriv/go-auth` module, pinned at
`v0.1.0`. The private repository and tag must exist before building the API
image outside the LPS local Go workspace.

## Endpoints

- `POST /api/v1/posts` accepts `{"topic":"..."}`. Topics must contain 1–500
  characters. The response includes the post and generated image path.
- `GET /api/v1/posts` lists saved Markdown posts and their generated images,
  newest first.
- `GET /api/v1/posts/{filename}` returns a saved post's content.
- `GET /post-image/{filename}` returns a generated PNG image.
- `GET /healthz` returns `{"status":"ok"}`.

The website serves the archive at `/poster/posts.html` and reads saved posts
through the list and content endpoints.

All API and image endpoints require an access token with the configured
audience in the `aud` claim. A matching frontend `azp` claim does not replace
the API audience. The chart README documents the Keycloak audience mapper and
curl examples: [`chart/README.md`](../chart/README.md).
