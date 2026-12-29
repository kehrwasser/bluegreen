deploy service="":
    bluegreen apply \
        --current compose.yml \
        --target compose.next.yml \
        --output compose.result.yml \
        {{ if service == "" { "" } else { "--service " + quote(service) } }} \
    && mv compose.result.yml compose.yml
