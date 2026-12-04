# Build environment for the GUI binary (Fyne needs cgo + X11/GL headers).
# Same Ubuntu release as the desktop, so the binary links against the same glibc.
# Go itself and the module cache are mounted from the host (see scripts/build.sh docker).
FROM ubuntu:24.04
RUN apt-get update \
 && DEBIAN_FRONTEND=noninteractive apt-get install -y --no-install-recommends \
      gcc libc6-dev pkg-config ca-certificates git \
      libgl1-mesa-dev xorg-dev libwayland-dev libxkbcommon-dev wayland-protocols \
 && rm -rf /var/lib/apt/lists/*
