# The API server as one small image, for EC2 or anywhere a container runs.
#
#   docker build -t workouter-api .
#   docker run --rm -p 8080:8080 -e DATABASE_URL=... -e GROQ_API_KEY=... -e API_TOKEN=... workouter-api
#
# The image also carries dbmigrate, so a deploy migrates with the same image it
# runs:
#   docker run --rm --entrypoint /app/dbmigrate -e DATABASE_URL=... workouter-api
# The migrations are embedded in the binary. Seeding is not in here: the seed
# reads his files from ../skill-v2 and ../plans and logs, and a deployed
# database is restored from the local one (A8), not re-seeded.

FROM golang:1.27-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/server ./cmd/server \
 && CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/dbmigrate ./cmd/dbmigrate

FROM gcr.io/distroless/static-debian12:nonroot
WORKDIR /app
COPY --from=build /out/server /out/dbmigrate /app/
COPY RULES_OF_CREATION.md /app/
EXPOSE 8080
# A token is required to listen beyond loopback; see cmd/server.
ENTRYPOINT ["/app/server", "-addr", ":8080", "-rules", "/app/RULES_OF_CREATION.md"]
