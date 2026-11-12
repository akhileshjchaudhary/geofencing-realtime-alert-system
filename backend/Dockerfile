# FILE OVERVIEW
# This file is the recipe Docker follows to package the backend into a single,
# self-contained "image" that can run on any server. Think of it as two kitchens:
# the first one (the "build" stage) has all the tools needed to compile the Go
# program, and the second one is a tiny, locked-down box that only contains the
# finished program. Shipping only the second box keeps the image small and safer.

# ---------- Stage 1: build the program ----------
# Start from an official image that already has the Go compiler installed.
# "alpine" is a very small Linux flavour, so downloads stay quick.
FROM golang:1.26-alpine AS build

# All following commands run inside the /src folder of this temporary kitchen.
WORKDIR /src

# Copy only the dependency lists first. Docker caches each step, so if the
# dependency lists have not changed the (slow) download below is skipped next time.
COPY go.mod go.sum ./
RUN go mod download

# Now copy the rest of the source code into the image.
COPY . .

# Compile the server into one executable file at /out/server.
#   CGO_ENABLED=0  -> produce a fully static binary that needs no system libraries
#   -trimpath      -> do not bake local folder names into the binary
#   -ldflags="-s -w" -> strip debugging symbols to make the file smaller
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/server ./cmd/server

# ---------- Stage 2: the tiny runtime box ----------
# "distroless" images contain no shell, no package manager, nothing except what
# the program needs. "nonroot" means the program runs as an unprivileged user,
# which limits the damage if the server were ever compromised.
FROM gcr.io/distroless/static-debian12:nonroot

# Take the finished executable from stage 1 and place it at /server.
COPY --from=build /out/server /server

# Document that the server listens on port 8080 inside the container
# (the real port can be changed with the PORT environment variable).
EXPOSE 8080

# The command that runs when the container starts: just the server itself.
ENTRYPOINT ["/server"]
