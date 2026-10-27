# The API server as one small image, for EC2 or anywhere a container runs.
#
#   docker build -t workouter-api .
#   docker run --rm -p 8080:8080 -e DATABASE_URL=... -e GROQ_API_KEY=... workouter-api
#
# The image also carries dbmigrate, so a deploy migrates with the same image it
# runs:
#   docker run --rm --entrypoint /app/dbmigrate -e DATABASE_URL=... workouter-api
# and budget, which a deploy runs against the database before it rolls: a day
# whose first request would not fit the gate stops the deploy, not the person's plan.
#   docker run --rm --entrypoint /app/budget -e DATABASE_URL=... workouter-api -rules /app/RULES_OF_CREATION.md
# and token, which mints a device's bearer token, shown once; the server stores only its hash:
#   docker run --rm --entrypoint /app/token -e DATABASE_URL=... workouter-api -new phone
# The migrations are embedded in the binary. Seeding is not in here: the seed
# reads data files from outside the repo, so a deployed database is restored
# from a dump rather than re-seeded.

FROM golang:1.27-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/server ./cmd/server \
 && CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/dbmigrate ./cmd/dbmigrate \
 && CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/budget ./cmd/budget \
 && CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/token ./cmd/token

FROM gcr.io/distroless/static-debian12:nonroot
WORKDIR /app
COPY --from=build /out/server /out/dbmigrate /out/budget /out/token /app/
COPY RULES_OF_CREATION.md /app/
EXPOSE 8080
# A live token (in the database) is required to listen beyond loopback; see cmd/server.
ENTRYPOINT ["/app/server", "-addr", ":8080", "-rules", "/app/RULES_OF_CREATION.md"]
