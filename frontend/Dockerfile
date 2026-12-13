FROM caddy:2-alpine AS verify
WORKDIR /work
COPY ["Баллы МАИ котлин демо/gradle", "gradle/"]
COPY ["Баллы МАИ котлин демо/gradlew", "Баллы МАИ котлин демо/build.gradle.kts", "Баллы МАИ котлин демо/settings.gradle.kts", "Баллы МАИ котлин демо/gradle.properties", "./"]
COPY ["Баллы МАИ котлин демо/kotlin-js-store", "kotlin-js-store/"]
COPY ["Баллы МАИ котлин демо/src", "src/"]
COPY release /release
RUN find . -type f | LC_ALL=C sort | xargs sha256sum > /tmp/inputs \
    && cmp /tmp/inputs /release/sources.sha256 \
    && cd /release && sha256sum -c bundle.sha256 \
    && mkdir /site && tar -xzf site.tar.gz -C /site

FROM caddy:2-alpine
RUN apk --no-cache upgrade
COPY --from=verify /site/ /srv/
