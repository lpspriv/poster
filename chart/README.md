# Poster Helm chart

Deploys the Poster Go API into the Helm release namespace. Flux targets the
release to `posterapi`; the website image serves the frontend.

## Private API service

The chart creates a ClusterIP Service and no Ingress. The API serves HTTPS on
container port `8443`, using the `api-lpspriv-com-tls` Secret. The Service
exposes port `8080` internally and targets that HTTPS listener. The website
proxies `/api/` and `/post-image/` to this Service over HTTPS and verifies the
certificate for `api.lpspriv.com`.

All API and generated-image routes require a Keycloak bearer access token.
The API validates tokens against `oidc.issuer` and requires the `oidc.audience`
value in the token's `aud` claim. The `azp` claim alone is not accepted as a
substitute for the API audience. `/healthz` remains unauthenticated for
Kubernetes probes.

The private shared Go auth module is downloaded while building the API image.
The publish script requires `GITHUB_TOKEN` with read access to
`github.com/lpspriv/go-auth`; it passes the token to BuildKit as a secret and
does not bake it into the image.

In the `lps-api` realm, configure the `lps-fe` client to include `poster-api`
as an audience in its access tokens (for example, with an Audience protocol
mapper assigned as a client scope). The website's Keycloak client ID and the
API audience serve different purposes: `lps-fe` identifies the frontend client;
`poster-api` identifies this API as a token recipient.

## Flux-managed resources

Flux creates the `posterapi` namespace and the `api-lpspriv-com-tls`
Certificate Secret. The Certificate must cover `api.lpspriv.com` and use the
production Hetzner DNS-01 ClusterIssuer. The website proxy uses that hostname
for TLS SNI and certificate verification when connecting to the internal
Service.

The chart does not create the namespace, Certificate, registry pull Secret, or
API credential Secret. Ansible generates the `regcred` SealedSecret for the
private registry. The API credential Secret needs `OPENAI_API_KEY` and
`SERPAPI_API_KEY`.

Helm keeps the posts PVC if the release is uninstalled, including when Flux
prunes the HelmRelease. The claim is then orphaned and must be managed or
deleted separately after its data is no longer needed.

## API

The API listens with HTTPS on port `8443` in the Pod. Its ClusterIP Service
uses port `8080`:

- `POST /api/v1/posts` accepts JSON `{"topic":"..."}` and returns the
  generated post and image path.
- `GET /api/v1/posts` lists saved Markdown posts and their generated images,
  newest first.
- `GET /api/v1/posts/{filename}` returns a saved post's content.
- `GET /post-image/{filename}` returns a generated image.
- `GET /healthz` is the Kubernetes health endpoint.

The website proxy preserves these paths. For example, the Poster page submits
to `https://lpspriv.com/api/v1/posts` with an `Authorization: Bearer` header.
For manual requests, use a Keycloak access token whose audience includes
`poster-api`:

```sh
export ACCESS_TOKEN='<Keycloak access token>'

curl --fail-with-body \
  -H "Authorization: Bearer ${ACCESS_TOKEN}" \
  https://lpspriv.com/api/v1/posts

curl --fail-with-body \
  -X POST \
  -H "Authorization: Bearer ${ACCESS_TOKEN}" \
  -H 'Content-Type: application/json' \
  -d '{"topic":"A topic to research"}' \
  https://lpspriv.com/api/v1/posts
```
