# Creamin

<p align="center">
    <img src="./.readme/logo.png" alt="Creamin Cat Logo">
    <p align="center">The creamiest selfhosted ingress</p>
    <p align="center">
        <a href="https://github.com/AlbinoDrought/creamin/blob/master/LICENSE"><img alt="AGPL-3.0 License" src="https://img.shields.io/github/license/AlbinoDrought/creamin"></a>
    </p>
</p>

Creamin is an opinionated selfhosted HTTP ingress. 

This is not intended for production use. This application is unlikely to function correctly.

Really, we just combine the beautiful Go [httputil/reverseproxy](https://go.dev/src/net/http/httputil/reverseproxy.go) with a Docker client.

Something that might surprise you: creamin doesn't include a LetsEncrypt client or other TLS certificate generation. Instead, you should bring your own certs from elsewhere - I recommend [go-acme/lego](https://github.com/go-acme/lego).

## Example

```yml
services:
  ingress:
    image: ghcr.io/albinodrought/creamin
    restart: unless-stopped
    network_mode: host
    volumes:
      - ./certs:/certs:ro # dump all your TLS certs here, we'll use them automatically (filewatcher + refresh every 19h)
      - /var/run/docker.sock:/var/run/docker.sock

  sample-container:
    image: ghcr.io/albinodrought/creamy-videos
    restart: unless-stopped
    volumes:
      - ./videos:/videos
    environment:
      - CREAMY_APP_URL=https://creamy-videos.example.com
      - CREAMY_VIDEO_DIR=/videos
      - CREAMY_HTTP_PORT=80
    labels:
      - 'creamin.enable=true'
      - 'creamin.host=creamy-videos.example.com'
      - 'creamin.scale-to-zero=true'
```

1. Run the above stack: `docker-compose up`
2. Generate a sample selfsigned cert: `openssl req -nodes -new -x509 -keyout ./certs/server.key -out ./certs/server.crt -subj "/CN=creamy-videos.example.com"`
3. Access the service: `curl --connect-to creamy-videos.example.com:443:localhost:443 -k https://creamy-videos.example.com`

## Mindset

We listen on ports `:80` and `:443`. On `:80`, we serve redirects to `:443`.

We ignore containers unless they have the label `creamin.enable=true`.

If a container has `creamin.host=creamy-videos.example.com`, we route all requests we receive on `:443` for `creamy-videos.example.com` to that container. We route to `:80` on that container, unless some other port was specified with `creamin.port=3000`.

Every thirty minutes, we look at our containers. If a container has `creamin.scale-to-zero=true` and has been running for over thirty minutes but hasn't received a request, we stop it.

If a request comes in for a stopped `creamin.scale-to-zero=true` container, we start it, block the request until it finishes, and return 503 if the container doesn't become ready within 5mins.

## Why

I use Traefik. I find Traefik configs are verbose. I've run into issues with Traefik not detecting changes to TLS certs.

I tried adding Sablier for scale-to-zero support. I ran into problems with Traefik not detecing the Sablier plugin, or Sablier not starting scale-to-zero until a container receives its first request, or Traefik<->Sablier blocking mode not working correctly after scale-to-zero.

I've previously used Go's `httputil/reverseproxy` and it worked great! It only takes like 5 minutes to setup a basic reverse proxy with it.

I've previously interacted with the Docker socket in Go - it also worked great!

Really, these are the only two things we need to make a nice ingress.

## What is missing?

There's no path, pathprefix, header, etc support: just hostname routing.

There's no support for multiple entrypoints or plaintext/HTTP requests.

There's no middleware.

There's no config files.
