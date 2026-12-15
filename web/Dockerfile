# SPA をビルドし、Caddy で配信する。/api は API Gateway(Floci)へ転送する。
# 転送先の設定(/shared/api.caddy)は setup サービスが terraform apply の後に書き出す。
FROM node:22 AS build
WORKDIR /app
COPY package.json package-lock.json ./
RUN npm ci
COPY . .
RUN npm run build

FROM caddy:2-alpine
COPY Caddyfile /etc/caddy/Caddyfile
COPY --from=build /app/dist /srv
