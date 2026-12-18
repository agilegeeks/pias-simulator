# Independent black-box client: Python + lxml + HTTPX, no imports from the Go server.
FROM python:3.13-slim
RUN apt-get update && apt-get install -y --no-install-recommends openssl zip ca-certificates && rm -rf /var/lib/apt/lists/*
COPY requirements.txt /tmp/requirements.txt
RUN pip install --no-cache-dir -r /tmp/requirements.txt
WORKDIR /work
