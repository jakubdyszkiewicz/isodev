---
title: API keys and OAuth
weight: 2
---

GitHub, Claude and Codex are built into the proxy. For any other service, describe it in your configuration: under `egress_proxy.api_keys` if it takes an API key, or under `egress_proxy.oauth` if it takes an OAuth access token. Every field is in the [configuration reference](../../configuration#egress_proxy).

The CA's [name constraints](../security#the-ca) list every host it may issue certificates for, so after adding hosts to either list, replace it:

```sh
isodev egress-proxy ca rotate
```

Until then, requests to the new hosts fail with a message that says so. The hosts of the built-in services can't be listed here.

## API keys

List the service's hosts and the headers that carry the key:

```yaml
egress_proxy:
  enabled: true
  api_keys:
    - name: example
      hosts: [api.example.com]
      modify_headers:
        replace:
          - name: Authorization
            value: "Bearer {token}"
environment:
  EXAMPLE_API_KEY: isodev-egress-proxy   # A placeholder for the client
```

Then store the key and recreate your containers:

```sh
isodev egress-proxy ca rotate               # The CA must cover the new host
isodev egress-proxy api-key set example
isodev egress-proxy api-key status
isodev up --recreate
```

[`modify_headers`](#modify_headers) says how the key gets into requests. With `replace`, as here, the client decides how it authenticates, and a request without a credential, such as loading a public page on the same host, doesn't get your key. The [OpenCode guide](../../guides/opencode) has a service that takes its key in either of two headers.

## OAuth services

For a service that takes an OAuth access token:

```yaml
egress_proxy:
  enabled: true
  oauth:
    - name: ai-gateway
      hosts: [ai-gateway.example.com]
      login:
        issuer: https://login.example.com
        client_id: xyz
        audience: api://asdf
        scope: scope1 scope2 offline_access
        redirect_url: http://localhost:9876/callback
      modify_headers:
        set:
          - name: Authorization
            value: "Bearer {token}"
        remove: [X-Api-Key]
```

Then log in:

```sh
isodev egress-proxy ca rotate           # The CA must cover the new hosts
isodev egress-proxy oauth login ai-gateway
isodev egress-proxy oauth status
isodev up --recreate
```

`oauth login` uses the settings under `login`: the authorization code flow with PKCE, as a public client without a secret. It opens the issuer's login page in your browser and listens on `redirect_url` only until the issuer redirects back. The proxy then adds the access token to requests to the service's hosts and refreshes it when it expires. Without a refresh token, which issuers usually give for the `offline_access` scope, you log in again when the access token expires.

[`modify_headers`](#modify_headers) says how the token gets into requests: here, every request gets an `Authorization` header, and the placeholder `X-Api-Key` that the client insists on sending is dropped.

## `modify_headers`

API keys and OAuth services put their credential into requests the same way, with three lists. In each value, `{token}` stands for the key or the access token.

| List | What it does | Use it when |
| --- | --- | --- |
| `replace` | Sets a header only in requests that already have it, whatever its value. | The client sends a placeholder in the right header. This is the usual case. |
| `set` | Sets a header on every request to the hosts. | The client can't send the header the service wants. |
| `remove` | Removes a header from every request. | The client insists on a header the service must not get, next to one from `set`. |

Prefer `replace`. With `set`, every request to the hosts carries the credential, also one that asked for none, so use it only for hosts that serve nothing but the API.

A header can appear in one list only, and a service needs at least one header under `replace` or `set`. Services are lists of entries with a unique `name`, which is what the commands take. If a rule applies to a request and no credential is stored, or the login has expired and can't be refreshed, the request fails with a message that says what to run.
