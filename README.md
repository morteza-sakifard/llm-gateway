# Sharif AI Platform LLM Gateway

Stateless LLM gateway

## TODO

- [ ] User management with database (caching user access tokens to RAM)
- [ ] Override available "model list" path to show all configured models in gateway.
- [ ] Sliding Window rate-limit
- [ ] Token count budget limit (by counting generated tokens from LLM response)
- [ ] Model management with database
- [ ] Accounting and billing (save and show each user's usage info)
- [ ] Web-based user interface

## Description of files

* `config.go`: loads configuration files.
* `example_config.json`: provides an example of json configuration.
* `main.go`: loads config and sets the router up.
* `router.go`: configures the router behavior.
* `ratelimiter.go`: implements a simple rate/budget limiter as an http request handler.
* `proxy.go`: implements request pass through to provider backends (LLMs)
* `middleware.go`: other middlewares. (e.g. authorization)
* `wrktest.lua`: simple `wrk` payload to stress test the gateway.

## Stress tesing

Here is a simple configuration to stress test the gateway using a mock LLM:

 ```json
 {
  "listen": ":8080",
  "debug": true,
  "users": {
    "token": {
      "limit": 1000000000,
      "budget": 1000000000,
      "models": [
        "mock"
      ]
    }
  },
  "models": {
    "mock": {
      "providers": [
        {
          "name": "mock",
          "url": "http://sut-q8000gpu-dev-01.ai-platform.ir:7010",
          "token": "testtoken"
        }
      ]
    }
  }
}
```

With the gateway running and `wrk` installed you can run the following to start a test:

```bash
$ wrk -t4 -c100 -d30s -s wrktest.lua http://localhost:8080/v1/chat/completions
```