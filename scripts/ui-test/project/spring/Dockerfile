# siparis.jar: Spring Boot 3 with Actuator, closed as Spring leaves it. yalin.jar: Spring Boot 4 without Actuator.
# sorgu.jar: Spring Boot 3 on the project's PostgreSQL, its p6spy turned off.
FROM maven:3.9-eclipse-temurin-21 AS build
COPY . /src
RUN mvn -q -B -f /src/full package && mvn -q -B -f /src/plain package && mvn -q -B -f /src/sql package
FROM eclipse-temurin:21-jre-alpine
COPY --from=build /src/full/target/app.jar /siparis.jar
COPY --from=build /src/plain/target/app.jar /yalin.jar
COPY --from=build /src/sql/target/app.jar /sorgu.jar
