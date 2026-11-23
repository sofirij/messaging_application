source .env

pg_restore --clean --if-exists --no-owner --dbname="$DB_URL" backup.dump