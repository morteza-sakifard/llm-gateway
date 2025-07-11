# Sharif AI Platform LLM Gateway

Here is a simple configuration to test the gateway using a mock LLM:

 ```json
 {
  "listen": ":8080",
  "debug": true,
  "redis": {
    "address": "localhost:6379",
    "password": "",
    "database": 0
  },
  "users": {
    "token": {
      "limit": 100000,
      "budget": 100000,
      "models": [
        "gpt-4",
        "mock"
      ]
    }
  },
  "models": {
    "gpt-4": {
      "providers": [
        {
          "name": "gpt-4",
          "url": "http://127.0.0.1:5455",
          "token": "sk-your-openai-token"
        }
      ],
      "pricing": {
        "input_token_price": 0.03,
        "output_token_price": 0.06
      }
    },
    "mock": {
      "providers": [
        {
          "name": "mock",
          "url": "http://127.0.0.1:5455",
          "token": "vllm-token-3"
        }
      ],
      "pricing": {
        "input_token_price": 0.1,
        "output_token_price": 0.5
      }
    }
  }
}

```

With the gateway running and `wrk` installed you can run the following to start a test:

```bash
$ wrk -t4 -c100 -d30s -s wrktest.lua http://localhost:8080/v1/chat/completions
```