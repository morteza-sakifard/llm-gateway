import json
import time
import requests
from typing import Dict, Any, Optional, List
from dataclasses import dataclass, asdict
from datetime import datetime
import logging

# Configure logging
logging.basicConfig(
    level=logging.INFO,
    format='%(asctime)s - %(levelname)s - %(message)s'
)
logger = logging.getLogger(__name__)


@dataclass
class TestResult:
    method: str
    url: str
    description: str
    status_code: int
    response_time_ms: float
    success: bool
    error_message: Optional[str] = None
    response_data: Optional[Dict[str, Any]] = None
    validation_errors: Optional[List[str]] = None


class LLMGatewayTestClient:
    def __init__(self, gateway_url: str, config_url: str, user_token: str, admin_token: str):
        self.gateway_url = gateway_url
        self.config_url = config_url
        self.user_token = user_token
        self.admin_token = admin_token
        self.test_results: List[TestResult] = []
        self.session = requests.Session()

    def _make_request(self, method: str, url: str, token: str = "",
                      data: Optional[Dict[str, Any]] = None,
                      description: str = "") -> TestResult:
        headers = {"Content-Type": "application/json"}
        if token:
            headers["Authorization"] = f"Bearer {token}"

        start_time = time.time()

        try:
            response = self.session.request(
                method=method,
                url=url,
                headers=headers,
                json=data,
                timeout=30
            )

            response_time_ms = (time.time() - start_time) * 1000

            try:
                response_data = response.json()
            except json.JSONDecodeError:
                response_data = {"raw_response": response.text}

            success = 200 <= response.status_code < 300
            error_message = None if success else f"HTTP {response.status_code}: {response.reason}"

            result = TestResult(
                method=method,
                url=url,
                description=description,
                status_code=response.status_code,
                response_time_ms=response_time_ms,
                success=success,
                error_message=error_message,
                response_data=response_data
            )

        except requests.exceptions.RequestException as e:
            result = TestResult(
                method=method,
                url=url,
                description=description,
                status_code=0,
                response_time_ms=(time.time() - start_time) * 1000,
                success=False,
                error_message=str(e)
            )

        self.test_results.append(result)
        return result

    def _validate_response_structure(self, result: TestResult,
                                     expected_fields: List[str]) -> List[str]:
        validation_errors = []

        if not result.response_data:
            validation_errors.append("No response data received")
            return validation_errors

        for field in expected_fields:
            if field not in result.response_data:
                validation_errors.append(f"Missing expected field: {field}")

        result.validation_errors = validation_errors
        return validation_errors

    def _log_test_result(self, result: TestResult):
        status = "✓ PASS" if result.success else "✗ FAIL"
        logger.info(f"{status} {result.method} {result.url}")
        logger.info(f"  Description: {result.description}")
        logger.info(f"  Status: {result.status_code}, Time: {result.response_time_ms:.1f}ms")

        if result.error_message:
            logger.error(f"  Error: {result.error_message}")

        if result.validation_errors:
            logger.warning(f"  Validation errors: {', '.join(result.validation_errors)}")

        logger.info("-" * 80)

    def test_configuration_server(self):
        logger.info(">>> Testing Configuration Server Endpoints (:8081)")

        # Test root info
        result = self._make_request("GET", f"{self.config_url}/",
                                    description="Get root info")
        self._validate_response_structure(result, ["service", "version", "endpoints"])
        self._log_test_result(result)

        # Health check before configuration
        result = self._make_request("GET", f"{self.config_url}/health",
                                    description="Health check before configuration")
        self._validate_response_structure(result, ["status", "message"])
        self._log_test_result(result)

        # Submit configuration
        config_payload = {
            "listen": ":8080",
            "redis": {"address": "localhost:6379", "password": "", "database": 0},
            "teams": {
                "team-alpha": {
                    "rate_limit": {"requests_per_minute": 1000, "tokens_per_minute": 50000},
                    "budget": 1500,
                    "keys": {
                        "token": {
                            "rate_limit": {"requests_per_minute": 200, "tokens_per_minute": 10000},
                            "models": ["vllm", "mock"]
                        }
                    }
                }
            },
            "models": {
                "vllm": {
                    "providers": [{"name": "test-vllm", "url": "http://127.0.0.1:5455", "token": "vllm-token"}],
                    "pricing": {"input_token_price": 0.3, "output_token_price": 0.6}
                },
                "mock": {
                    "providers": [{"name": "test-mock", "url": "http://127.0.0.1:5455", "token": "mock-token"}]
                }
            }
        }

        result = self._make_request("POST", f"{self.config_url}/config",
                                    token=self.admin_token, data=config_payload,
                                    description="Submit initial configuration")
        self._validate_response_structure(result, ["status", "message"])
        self._log_test_result(result)

        # Health check after configuration
        result = self._make_request("GET", f"{self.config_url}/health",
                                    description="Health check after configuration")
        self._validate_response_structure(result, ["status", "message"])
        self._log_test_result(result)

        # Wait for main gateway to initialize
        logger.info("Waiting for main gateway to initialize...")
        time.sleep(5)

    def test_admin_endpoints(self):
        logger.info(">>> Testing Admin Endpoints (:8080/admin)")

        # Health checks
        result = self._make_request("GET", f"{self.gateway_url}/admin/health",
                                    token=self.admin_token,
                                    description="Admin health check")
        self._validate_response_structure(result, ["status"])
        self._log_test_result(result)

        result = self._make_request("GET", f"{self.gateway_url}/admin/health/models",
                                    token=self.admin_token,
                                    description="Check health of all models")
        self._validate_response_structure(result, ["timestamp", "total_models", "models"])
        self._log_test_result(result)

        # Team management
        team_payload = {
            "rate_limit": {"requests_per_minute": 100, "tokens_per_minute": 1000},
            "budget": 500
        }

        result = self._make_request("POST", f"{self.gateway_url}/admin/teams/team-beta",
                                    token=self.admin_token, data=team_payload,
                                    description="Create a new team")
        self._validate_response_structure(result, ["message"])
        self._log_test_result(result)

        result = self._make_request("GET", f"{self.gateway_url}/admin/teams",
                                    token=self.admin_token,
                                    description="List all teams")
        self._log_test_result(result)

        result = self._make_request("GET", f"{self.gateway_url}/admin/teams/team-beta",
                                    token=self.admin_token,
                                    description="Get a specific team")
        self._validate_response_structure(result, ["rate_limit", "budget"])
        self._log_test_result(result)

        # Update team properties
        result = self._make_request("PUT", f"{self.gateway_url}/admin/teams/team-beta/rpm?limit=150",
                                    token=self.admin_token,
                                    description="Update team RPM")
        self._validate_response_structure(result, ["message"])
        self._log_test_result(result)

        result = self._make_request("PUT", f"{self.gateway_url}/admin/teams/team-beta/tpm?limit=1500",
                                    token=self.admin_token,
                                    description="Update team TPM")
        self._validate_response_structure(result, ["message"])
        self._log_test_result(result)

        result = self._make_request("PUT", f"{self.gateway_url}/admin/teams/team-beta/budget?budget=750",
                                    token=self.admin_token,
                                    description="Update team budget")
        self._validate_response_structure(result, ["message"])
        self._log_test_result(result)

        result = self._make_request("POST", f"{self.gateway_url}/admin/teams/team-beta/usage/reset",
                                    token=self.admin_token,
                                    description="Reset team usage counter")
        self._validate_response_structure(result, ["message"])
        self._log_test_result(result)

        # Key management
        key_payload = {
            "rate_limit": {"requests_per_minute": 50, "tokens_per_minute": 500},
            "models": ["vllm"]
        }

        result = self._make_request("POST", f"{self.gateway_url}/admin/teams/team-beta/keys/token-beta",
                                    token=self.admin_token, data=key_payload,
                                    description="Create a new key for team-beta")
        self._validate_response_structure(result, ["message"])
        self._log_test_result(result)

        result = self._make_request("GET", f"{self.gateway_url}/admin/teams/team-beta/keys/token-beta",
                                    token=self.admin_token,
                                    description="Get a specific key")
        self._validate_response_structure(result, ["team_id", "rate_limit", "models"])
        self._log_test_result(result)

        # Update key
        updated_key_payload = {
            "rate_limit": {"requests_per_minute": 60, "tokens_per_minute": 600},
            "models": ["vllm", "mock"]
        }

        result = self._make_request("PUT", f"{self.gateway_url}/admin/teams/team-beta/keys/token-beta",
                                    token=self.admin_token, data=updated_key_payload,
                                    description="Update a key's configuration")
        self._validate_response_structure(result, ["message"])
        self._log_test_result(result)

        result = self._make_request("GET", f"{self.gateway_url}/admin/keys",
                                    token=self.admin_token,
                                    description="List all keys")
        self._log_test_result(result)

        # Update key limits
        result = self._make_request("PUT", f"{self.gateway_url}/admin/teams/team-beta/keys/token-beta/rpm?limit=55",
                                    token=self.admin_token,
                                    description="Update key RPM")
        self._validate_response_structure(result, ["message"])
        self._log_test_result(result)

        result = self._make_request("PUT", f"{self.gateway_url}/admin/teams/team-beta/keys/token-beta/tpm?limit=550",
                                    token=self.admin_token,
                                    description="Update key TPM")
        self._validate_response_structure(result, ["message"])
        self._log_test_result(result)

        # Model management
        model_payload = {
            "providers": [{"name": "new-provider", "url": "http://localhost:9999", "token": "new-token"}],
            "pricing": {"input_token_price": 0.1, "output_token_price": 0.2}
        }

        result = self._make_request("POST", f"{self.gateway_url}/admin/models/new-model",
                                    token=self.admin_token, data=model_payload,
                                    description="Create a new model")
        self._validate_response_structure(result, ["message"])
        self._log_test_result(result)

        result = self._make_request("GET", f"{self.gateway_url}/admin/models",
                                    token=self.admin_token,
                                    description="List all models")
        self._log_test_result(result)

        result = self._make_request("GET", f"{self.gateway_url}/admin/models/new-model",
                                    token=self.admin_token,
                                    description="Get a specific model")
        self._validate_response_structure(result, ["providers", "pricing"])
        self._log_test_result(result)

        # Update model
        updated_model_payload = {
            "providers": [
                {"name": "new-provider-updated", "url": "http://localhost:9998", "token": "new-token-updated"}],
            "pricing": {"input_token_price": 0.15, "output_token_price": 0.25}
        }

        result = self._make_request("PUT", f"{self.gateway_url}/admin/models/new-model",
                                    token=self.admin_token, data=updated_model_payload,
                                    description="Update a model")
        self._validate_response_structure(result, ["message"])
        self._log_test_result(result)

        # Usage management
        result = self._make_request("GET", f"{self.gateway_url}/admin/usage",
                                    token=self.admin_token,
                                    description="Get usage for all keys")
        self._log_test_result(result)

        result = self._make_request("GET", f"{self.gateway_url}/admin/usage/token",
                                    token=self.admin_token,
                                    description="Get usage for a specific key")
        self._validate_response_structure(result, ["minute_request_count", "minute_token_count", "usage_cost"])
        self._log_test_result(result)

        result = self._make_request("POST", f"{self.gateway_url}/admin/usage/token/reset",
                                    token=self.admin_token,
                                    description="Reset a key's usage counter")
        self._validate_response_structure(result, ["message"])
        self._log_test_result(result)

        # Cleanup
        logger.info(">>> Cleaning up created resources")

        result = self._make_request("DELETE", f"{self.gateway_url}/admin/models/new-model",
                                    token=self.admin_token,
                                    description="Delete the new model")
        self._validate_response_structure(result, ["message"])
        self._log_test_result(result)

        result = self._make_request("DELETE", f"{self.gateway_url}/admin/teams/team-beta/keys/token-beta",
                                    token=self.admin_token,
                                    description="Delete the new key")
        self._validate_response_structure(result, ["message"])
        self._log_test_result(result)

        result = self._make_request("DELETE", f"{self.gateway_url}/admin/teams/team-beta",
                                    token=self.admin_token,
                                    description="Delete the new team")
        self._validate_response_structure(result, ["message"])
        self._log_test_result(result)

    def test_proxy_endpoints(self):
        """Test proxy endpoints"""
        logger.info(">>> Testing Proxy Endpoints (:8080/v1)")

        # List models
        result = self._make_request("GET", f"{self.gateway_url}/v1/models",
                                    token=self.user_token,
                                    description="List available models for the user key")
        # Validate response is a list
        if result.response_data and isinstance(result.response_data, list):
            logger.info(f"  Available models: {result.response_data}")
        else:
            result.validation_errors = ["Response should be a list of model names"]
        self._log_test_result(result)

        # Chat completions
        chat_payload = {
            "model": "mock",
            "messages": [{"role": "user", "content": "This is a test."}],
            "max_tokens": 5
        }

        result = self._make_request("POST", f"{self.gateway_url}/v1/chat/completions",
                                    token=self.user_token, data=chat_payload,
                                    description="Proxy a chat completion request")
        self._validate_response_structure(result, ["choices", "model", "usage"])
        self._log_test_result(result)

    def run_all_tests(self):
        logger.info("Starting LLM Gateway API tests...")
        logger.info("=" * 80)

        try:
            self.test_configuration_server()
            self.test_admin_endpoints()
            self.test_proxy_endpoints()
        except Exception as e:
            logger.error(f"Test execution failed: {e}")

        self.generate_test_report()

    def generate_test_report(self):
        """Generate and save test report"""
        total_tests = len(self.test_results)
        passed_tests = sum(1 for result in self.test_results if result.success)
        failed_tests = total_tests - passed_tests

        summary = {
            "timestamp": datetime.now().isoformat(),
            "total_tests": total_tests,
            "passed": passed_tests,
            "failed": failed_tests,
            "success_rate": f"{(passed_tests / total_tests) * 100:.1f}%" if total_tests > 0 else "0%",
            "test_results": [asdict(result) for result in self.test_results]
        }

        # Save detailed results to JSON
        with open("api_test_results.json", "w") as f:
            json.dump(summary, f, indent=2)

        # Print summary
        logger.info("=" * 80)
        logger.info("TEST SUMMARY")
        logger.info("=" * 80)
        logger.info(f"Total Tests: {total_tests}")
        logger.info(f"Passed: {passed_tests}")
        logger.info(f"Failed: {failed_tests}")
        logger.info(f"Success Rate: {summary['success_rate']}")
        logger.info(f"Detailed results saved to: api_test_results.json")

        if failed_tests > 0:
            logger.warning("\nFailed Tests:")
            for result in self.test_results:
                if not result.success:
                    logger.warning(f"  - {result.method} {result.url}: {result.error_message}")


if __name__ == "__main__":
    client = LLMGatewayTestClient(
        gateway_url="http://localhost:8080",
        config_url="http://localhost:8081",
        user_token="token",
        admin_token="admin-token"
    )

    client.run_all_tests()