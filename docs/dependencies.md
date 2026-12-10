# Dependency review

The Go CLI uses the standard library. The application fixture uses Spring Boot and the PostgreSQL JDBC driver. The Dockerfiles pin the Go, Maven, and Temurin images by digest. The sandbox also pins PostgreSQL by digest.

| Dependency family | License |
| --- | --- |
| Go | BSD 3-Clause |
| Spring Boot, Spring Framework, Tomcat, Jackson, HikariCP, Micrometer, SnakeYAML, Log4j, and Maven | Apache License 2.0 |
| PostgreSQL | PostgreSQL License |
| PostgreSQL JDBC | BSD 2-Clause |
| SLF4J | MIT |
| Logback | EPL 2.0 or LGPL 2.1 only |
| Jakarta Annotations | EPL 2.0 or GPL 2 with Classpath Exception |
| HdrHistogram | CC0 or BSD 2-Clause |
| LatencyUtils | CC0 |
| Eclipse Temurin OpenJDK | GPL 2 with Classpath Exception |

The Java library metadata comes from the resolved Maven POMs and their parents. Container images also ship operating-system packages under their own terms. This inventory covers the code and principal runtime dependencies. [Go license](https://go.dev/LICENSE) · [PostgreSQL license](https://www.postgresql.org/about/licence/) · [Spring Boot license](https://github.com/spring-projects/spring-boot/blob/main/LICENSE.txt) · [PostgreSQL JDBC license](https://github.com/pgjdbc/pgjdbc/blob/master/LICENSE) · [Logback license](https://logback.qos.ch/license.html) · [Temurin license information](https://adoptium.net/about)
