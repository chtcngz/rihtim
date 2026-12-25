# Spring Boot + Vue, to try the IDE switch on

`order-service` calls `catalog-service` over HTTP and sends it an event over Kafka; both keep their data in
PostgreSQL. The Vue UI shows which copy of each service answers. Only Traefik publishes a port.

```bash
rihtim -C examples/spring-vue up        # http://localhost
```

Port 80 taken? Rıhtım moves the gateway to 8080 and says so.

## A service from the IDE

```bash
rihtim -C examples/spring-vue env order-service   # its environment, also in .rihtim/env/order-service.env
```

Run or debug `OrderApplication` with that environment. Within seconds the page shows your computer's name at
`order-service`, and its container is stopped. Stop it, and the container comes back after 20 seconds. The same
goes for `catalog-service`, and for both at once.

## The UI from the IDE

```bash
cd ui && npm install && npm run dev -- --host
```

Keep using http://localhost: the page now comes from Vite, with hot reload, and `/api` still goes through the gateway.
