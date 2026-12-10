FROM maven:3.9.11-eclipse-temurin-21@sha256:6fdc855a6ed81d288ca7ca37ac6ff5e9308b612485c0801d70b25a858c83d237 AS build
WORKDIR /src
COPY pom.xml ./
RUN mvn --batch-mode --no-transfer-progress dependency:go-offline
COPY src/ src/
RUN mvn --batch-mode --no-transfer-progress package

FROM eclipse-temurin:21-jre-alpine@sha256:5d7689f47d670aca766b9503a70bccc2d73b4eb9221ae8f714ae958313c4ce70 AS jre
WORKDIR /app
ENV JAVA_TOOL_OPTIONS="-XX:MaxRAM=384m -XX:MaxRAMPercentage=65 -XX:ActiveProcessorCount=2 -XX:+ExitOnOutOfMemoryError"
USER 65532:65532
ENTRYPOINT ["java", "-jar", "/app/commerce.jar"]

FROM jre AS runtime
COPY --chmod=0444 --from=build /src/target/commerce-1.0.0.jar /app/commerce.jar

FROM runtime AS baseline
ENV COMMERCE_REFUND_MULTIPLIER=1 COMMERCE_ORDER_PREFIX=baseline-order-

FROM runtime AS candidate
ENV COMMERCE_REFUND_MULTIPLIER=2 COMMERCE_ORDER_PREFIX=candidate-order-

FROM jre AS runtime-native
COPY --chmod=0444 target/commerce-1.0.0.jar /app/commerce.jar

FROM runtime-native AS baseline-native
ENV COMMERCE_REFUND_MULTIPLIER=1 COMMERCE_ORDER_PREFIX=baseline-order-

FROM runtime-native AS candidate-native
ENV COMMERCE_REFUND_MULTIPLIER=2 COMMERCE_ORDER_PREFIX=candidate-order-
