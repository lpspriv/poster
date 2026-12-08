# Poster Helm chart

Deploys the Poster Go API into the Helm release namespace. Flux targets the
release to `posterapi`; the website image serves the frontend.

## Private API service

The chart creates a ClusterIP Service and no Ingress. The API serves HTTPS on
container port `8443`, using the `api-lpspriv-com-tls` Secret. The Service
exposes port `8080` internally and targets that HTTPS listener. The website
proxies `/api/` and `/post-image/` to this Service over HTTPS and verifies the
certificate for `api.lpspriv.com`.

The API is unauthenticated in this stage. It has no dedicated public API
hostname, but requests remain publicly accessible through the website proxy
until authentication is added.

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
to `https://lpspriv.com/api/v1/posts`.
