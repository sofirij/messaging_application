docker run -dt                                             \
  --env-file .env                                          \
  -p 9000:9000 -p 9001:9001                                \
  -v $HOME/minio-test/data:/mnt/data                            \
  -v $HOME/minio-test/minio.license:/minio.license              \
  -v $HOME/minio-test/certs:/etc/minio/certs                    \
  --name "aistor-test"                                   \
  quay.io/minio/aistor/minio:latest minio server /mnt/data \
  --license /minio.license                                 \
  --certs-dir /etc/minio/certs                             
