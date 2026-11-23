docker run -dt                                             \
  --env-file .env                                          \
  -p 9000:9000 -p 9001:9001                                \
  -v $HOME/minio/data:/mnt/data                            \
  -v $HOME/minio/minio.license:/minio.license              \
  -v $HOME/minio/certs:/etc/minio/certs                    \
  --name "aistor-server"                                   \
  quay.io/minio/aistor/minio:latest minio server /mnt/data \
  --license /minio.license                                 \
  --certs-dir /etc/minio/certs                             
