FROM node:22-alpine AS web
WORKDIR /app
COPY package.json package-lock.json ./
RUN npm ci --ignore-scripts
COPY index.html tsconfig.json vite.config.ts postcss.config.cjs ./
COPY public ./public
COPY src ./src
RUN npm run build

FROM golang:1.25-alpine AS api
WORKDIR /src
COPY go.mod ./
COPY api ./api
COPY auth ./auth
COPY config ./config
COPY cmd ./cmd
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/glance ./cmd/devserver

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=api /out/glance /glance
COPY --from=web /app/dist /dist
ENV GLANCE_BIND=0.0.0.0 GLANCE_STATIC_DIR=/dist PORT=8080
EXPOSE 8080
USER nonroot
ENTRYPOINT ["/glance"]
