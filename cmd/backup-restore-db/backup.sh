source .env

pg_dump --format=custom --file=backup.dump "$DB_URL"