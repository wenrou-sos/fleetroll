FROM golang:1.24-bookworm

ENV GOTOOLCHAIN=local

RUN apt-get update && apt-get install -y --no-install-recommends curl ca-certificates \
    && curl -fsSL https://deb.nodesource.com/setup_20.x | bash - \
    && apt-get install -y --no-install-recommends nodejs \
    && rm -rf /var/lib/apt/lists/*

WORKDIR /app

COPY go.mod go.sum ./
RUN go mod download

COPY frontend/package.json frontend/package-lock.json ./frontend/
RUN cd frontend && npm install --ignore-scripts

COPY . .

RUN go build ./... && cd frontend && npm run build

CMD ["bash"]
