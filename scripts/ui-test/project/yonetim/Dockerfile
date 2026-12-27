# The page at /yonetim, and at /eski without a source map.
FROM node:22-alpine AS build
WORKDIR /src
COPY package.json package-lock.json ./
RUN npm ci --no-audit --no-fund
COPY . .
RUN npm run build && ESKI=1 npm run build -- --outDir /eski
FROM nginx:1.27.3-alpine
COPY --from=build /src/dist /usr/share/nginx/html/yonetim
COPY --from=build /eski /usr/share/nginx/html/eski
