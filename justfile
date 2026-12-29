deploy service="":
    if [ -f compose.yml ]; then \
        project=$(docker compose -f compose.yml config --format json | jq -er .name) && \
        delegate=$(docker ps -aq --filter "label=io.bluegreen.project=$project" --filter "name=^/bluegreen-$project-delegate$") && \
        if [ -z "$delegate" ]; then bluegreen delegate up --project "$project"; fi; \
    fi
    bluegreen apply \
        --current compose.yml \
        --target compose.next.yml \
        --output compose.result.yml \
        {{ if service == "" { "" } else { "--service " + quote(service) } }} \
    && mv compose.result.yml compose.yml
