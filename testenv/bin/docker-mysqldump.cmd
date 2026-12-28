@echo off
docker exec -i -e MYSQL_PWD="%MYSQL_PWD%" netivo-test-mysql-source mysqldump %*
