# Sharif AI Platform LLM Gateway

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
        "gpt-3.5-turbo",
        "claude-3-opus",
        "mock"
      ]
    },
    "premium-user": {
      "limit": 5000,
      "budget": 5000,
      "models": [
        "gpt-4",
        "gpt-3.5-turbo",
        "claude-3-opus"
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
    "gpt-3.5-turbo": {
      "providers": [
        {
          "name": "gpt-3.5-turbo",
          "url": "http://127.0.0.1:5455",
          "token": "sk-your-openai-token"
        }
      ],
      "pricing": {
        "input_token_price": 0.0015,
        "output_token_price": 0.002
      }
    },
    "claude-3-opus": {
      "providers": [
        {
          "name": "claude-3-opus-20240229",
          "url": "http://127.0.0.1:5455",
          "token": "sk-ant-your-anthropic-token"
        }
      ],
      "pricing": {
        "input_token_price": 0.015,
        "output_token_price": 0.075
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
        "input_token_price": 1,
        "output_token_price": 5
      }
    }
  }
}
```

With the gateway running and `wrk` installed you can run the following to start a test:
```bash
$ wrk -t4 -c100 -d30s -s wrktest.lua http://localhost:8080/v1/chat/completions
```