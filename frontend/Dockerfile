# Build from repository root:
#   docker build -f frontend/Dockerfile .
# Uses prebuilt frontend/public/static stylesheets when vnoj/resources is absent.
FROM node:22-alpine AS builder

WORKDIR /workspace/frontend
COPY frontend/package*.json ./
RUN npm ci --ignore-scripts

COPY frontend/ ./
RUN npx nuxt prepare && npm run build

# Runtime stage
FROM node:22-alpine

WORKDIR /app
ENV NODE_ENV=production
ENV HOST=0.0.0.0
ENV PORT=3000

COPY --from=builder /workspace/frontend/.output ./.output

EXPOSE 3000

CMD ["node", ".output/server/index.mjs"]
