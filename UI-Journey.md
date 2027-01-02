# RewardFlow UI Journey

This guide describes the local dashboard flow and the expected state at each step. The demo bearer token is `local-demo-token` and is only used in the browser session.

## 1. Open the dashboard

Start the demo and open [http://127.0.0.1:8080](http://127.0.0.1:8080):

```sh
./demo.sh
```

The dashboard confirms that the service is ready and shows the engagement, reward, partner route, and callback summary cards.

![Dashboard overview](docs/screenshots/dashboard-overview.png)

## 2. Enter the demo details

Use the following initial values:

| Field | Demo value |
| --- | --- |
| Publisher ID | `PUB-DEMO-001` |
| Demo bearer token | `local-demo-token` |
| User reference | `USER-DEMO-001` |
| Payout integration | OAuth2 client credentials or Mutual TLS certificate |
| Session duration | `600` seconds |

A 600-second session qualifies for the 100-point reward tier.

## 3. Submit the engagement

Select a payout integration and choose **Run reward flow**.

- OAuth2 uses the `CAM-DEMO-001` campaign and a local client-credentials authorization mock.
- mTLS uses the `CAM-DEMO-MTLS-001` campaign and a local certificate-verified payout mock.
- The engagement API returns HTTP `202` with a correlation ID.
- The UI shows the correlation ID and moves the processing journey from `SENDING` toward delivery.

## 4. Follow processing

The processing journey has four stages:

1. **Engagement accepted**: the publisher event is stored and sent to the in-memory outbox.
2. **Reward calculated**: the reward engine applies the active rule and campaign limits.
3. **Partner payout**: the OAuth2 or mTLS mock accepts the idempotent payout.
4. **Signed callback**: the local publisher simulator verifies the HMAC signature and acknowledges delivery.

The completed view shows summary totals, the processing status, recent reward entries, and callback history.

![Completed dashboard journey](docs/screenshots/dashboard-completed.png)

## 5. Review the responsive layout

The dashboard uses a stacked layout on narrow screens while retaining the summary cards and four-stage journey.

![Dashboard mobile layout](docs/screenshots/dashboard-mobile.png)

## 6. Refresh or retry

- Choose **Refresh** to reload statistics, reward records, and callback deliveries.
- Submit another engagement to create a new event and correlation ID.
- A duration below 300 seconds is accepted but is not eligible for a reward.
- Callback retry and dead-letter states are reflected in the callback status pill and summary footers.

## 7. Try callback failure scenarios

Stop the default demo and start a scenario from the terminal:

```sh
./demo.sh retry
./demo.sh dead-letter
```

The `retry` scenario first returns HTTP `429` and then succeeds on the next attempt. The `dead-letter` scenario returns HTTP `400` and prevents a successful callback. Use `./demo.sh --check retry` or `./demo.sh --check dead-letter` to verify the scenario automatically.

## Related documentation

- [README](README.md)
- [Architecture diagram](.github/modernize/assessment/engines/facts/architecture-diagram.md)
- [OpenAPI specification](docs/openapi.yaml)
