FROM maven:3.9-eclipse-temurin-17 AS build
WORKDIR /src
COPY pom.xml .
RUN mvn -q -B dependency:go-offline
COPY src ./src
RUN mvn -q -B package -DskipTests

FROM eclipse-temurin:17-jre
RUN useradd --system --uid 10001 app
COPY --from=build /src/target/reports-0.1.0.jar /app.jar
USER 10001
EXPOSE 8089
ENTRYPOINT ["java", "-jar", "/app.jar"]
