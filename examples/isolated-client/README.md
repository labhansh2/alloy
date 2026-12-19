# Scoped Go client in Docker

From the repository root, with Go and a trusted local Linux Docker engine:

```sh
DOCKER_CONTEXT=colima-alloy-alpha ALLOY_TEST_DOCKER=1 go test -race -count=1 -v ./examples/isolated-client
```

Select your own Docker context if its name differs. Without the opt-in the test skips. Check for `PASS` on `TestIsolatedClient` and `TestIsolatedClientWithSameUserAccess`; `-count=1` prevents a cached result.

The host starts two fake HTTP services and an embedded Alloy server on `127.0.0.1`. It cross-compiles [the consumer](main.go) for the daemon architecture and builds a scratch image from just that binary and a Dockerfile. Each non-root container receives the endpoint as an argument and a single read-only token file. The host creates each file in a private `0700` directory under `~/.cache` so the VM can mount it. Only the file is mounted; its `0444` mode lets the container's distinct UID read it.

The consumer checks that named lookup of `isolated` fails, reads a report and publishes `reports.read`. Direct requests with the `owner` label must still get 403 for the private resource and subject, and 401 for altered or absent credentials. The host restarts the same containers after revocation and expiry, expects 401, and checks that only the two authorized reads reached the upstreams. It inspects Docker settings and scans captured output for the generated credentials.

The second test runs the same consumer against a host with `server.SameUser()` enabled. While the container's report request is in flight, a host node resolves `ServerName: "isolated"` and uses the private gateway and subject the container cannot access. The host can still do that work after the scoped credentials expire or are revoked. Explicit host clients with scoped, incorrect or missing tokens cannot inherit the discoverable authority. The host uses temporary discovery and event paths and its own disposable storage namespace; Docker and the bind mount still use the real home directory.

## Networking and cleanup

On native Linux, use `ALLOY_TEST_DOCKER=1 go test -race -count=1 -v ./examples/isolated-client` with a local Docker daemon. Each test creates a temporary internal bridge and maps `host.docker.internal` to its private IPv4 gateway. A test-only HTTP relay binds that gateway on an ephemeral port and forwards to the one loopback Alloy listener. The consumer has no host network or Docker socket. The test removes the relay and network on exit. Use a trusted, isolated host: credentials on this link are disposable and travel over HTTP.

On macOS arm64 with Colima (`colima-alloy-alpha`), the consumer reached the Mac's loopback listener through `host.docker.internal` on Docker's default bridge. If the probe fails, check VM DNS and loopback forwarding. If Docker injects proxy environment variables, disable that configuration for this run. Keep Alloy bound to loopback and use a compatible local VM. The default macOS bridge allows outbound connections; this test assumes a trusted Docker daemon and host route for plaintext HTTP.

The test removes containers, image tag, temporary event state and secret directories on success or failure. After a forced interruption, inspect `docker image ls 'alloy-isolated:*'` in the same context, then `docker ps -a --filter ancestor=IMAGE`. Remove the matching containers with `docker rm -f ID`, the image with `docker image rm IMAGE` and the corresponding `~/.cache/alloy-isolated-*` directories. Docker may retain build cache containing the binary. Credentials are generated after the build.
