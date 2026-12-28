#!/bin/sh
# Inicializa MinIO de forma idempotente (se ejecuta en el servicio minio-init):
#   1. crea el bucket;
#   2. lectura anonima SOLO de objetos bajo submissions/ (sin listar ni escribir);
#   3. crea la cuenta de servicio de la API con permisos minimos sobre el bucket
#      (leer, subir y borrar objetos; no administra MinIO ni otros buckets).
set -eu

: "${MINIO_ROOT_USER:?}" "${MINIO_ROOT_PASSWORD:?}" "${MINIO_BUCKET:?}"
: "${MINIO_APP_ACCESS_KEY:?}" "${MINIO_APP_SECRET_KEY:?}"
ENDPOINT="${MINIO_INTERNAL_URL:-http://minio:9000}"

mc alias set local "$ENDPOINT" "$MINIO_ROOT_USER" "$MINIO_ROOT_PASSWORD" >/dev/null

mc mb --ignore-existing "local/$MINIO_BUCKET"

cat > /tmp/public-read.json <<JSON
{
  "Version": "2012-10-17",
  "Statement": [
    {
      "Effect": "Allow",
      "Principal": {"AWS": ["*"]},
      "Action": ["s3:GetObject"],
      "Resource": ["arn:aws:s3:::${MINIO_BUCKET}/submissions/*"]
    }
  ]
}
JSON
mc anonymous set-json /tmp/public-read.json "local/$MINIO_BUCKET"

cat > /tmp/app-policy.json <<JSON
{
  "Version": "2012-10-17",
  "Statement": [
    {
      "Effect": "Allow",
      "Action": ["s3:ListBucket", "s3:GetBucketLocation"],
      "Resource": ["arn:aws:s3:::${MINIO_BUCKET}"]
    },
    {
      "Effect": "Allow",
      "Action": ["s3:GetObject", "s3:PutObject", "s3:DeleteObject"],
      "Resource": ["arn:aws:s3:::${MINIO_BUCKET}/*"]
    }
  ]
}
JSON
mc admin policy create local accesspath-app /tmp/app-policy.json 2>/dev/null \
  || mc admin policy remove local accesspath-app >/dev/null 2>&1 && mc admin policy create local accesspath-app /tmp/app-policy.json

if ! mc admin user info local "$MINIO_APP_ACCESS_KEY" >/dev/null 2>&1; then
  mc admin user add local "$MINIO_APP_ACCESS_KEY" "$MINIO_APP_SECRET_KEY"
fi
mc admin policy attach local accesspath-app --user "$MINIO_APP_ACCESS_KEY" 2>/dev/null || true
echo "minio-init: ok"
