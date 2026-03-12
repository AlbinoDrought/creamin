#!/bin/sh

set -xe

mkdir -p certs videos

rm certs/server.crt certs/server.key -f

openssl req  -nodes -new -x509  \
  -keyout ./certs/server.key \
  -out ./certs/server.crt \
  -subj "/C=US/ST=State/L=City/O=company/OU=Com/CN=*.example.localhost" \
  -addext "subjectAltName=DNS:*.example.localhost,DNS:example.localhost"
