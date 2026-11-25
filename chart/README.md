# Poster Helm chart

Deploys the Poster Go API into the Helm release namespace. Flux sets the
release target to `posterapi`. The frontend is served by the website image;
this chart deploys only the API.

## Public route

The Ingress serves `https://api.lpspriv.com/poster`. Traefik removes the
`/poster` prefix and forwards requests to the API Service on port `8080`.
The API Ingress currently has no authentication middleware. The website at
`https://lpspriv.com/poster/` also proxies requests to the API's ClusterIP
service. Both routes are unauthenticated until the planned Keycloak access
control is added.

The chart allows CORS from `https://lpspriv.com` and
`https://www.lpspriv.com` for browser requests from the website.

## Flux-managed resources

Flux creates the `posterapi` namespace and the TLS Secret
`api-lpspriv-com-tls`. The Certificate must cover `api.lpspriv.com` and use the
production Hetzner DNS-01 ClusterIssuer. The public DNS record for
`api.lpspriv.com` must point to Traefik.

The chart does not create the namespace, Certificate, registry pull Secret, or
API credential Secret. Ansible generates the `regcred` SealedSecret for the
private registry. Create the API credential Secret before exposing the route;
it needs `OPENAI_API_KEY` and `SERPAPI_API_KEY`.

Helm keeps the posts PVC if the release is uninstalled, including when Flux
prunes the HelmRelease. The claim is then orphaned and must be managed or
deleted separately after its data is no longer needed.

## API

The API listens on port `8080` inside the cluster:

- `POST /api/v1/posts` accepts JSON `{"topic":"..."}` and returns the
  generated post and image path.
- `GET /POSTS/{filename}` returns a generated image.
- `GET /healthz` is the Kubernetes health endpoint.

The Ingress adds `/poster` to these paths externally. For example, submit to
`https://api.lpspriv.com/poster/api/v1/posts`.
