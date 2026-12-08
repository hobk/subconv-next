# Hobk server-managed profile

This deployment uses one persistent workspace for authenticated management sessions.
All signed-in devices use the same server-side configuration under `/data/workspaces/`;
subscription sources, manual nodes, node overrides, routing rules, and policy groups are
therefore shared instead of being kept in browser-local drafts. The workspace is marked
`persistent` in its metadata and is excluded from TTL cleanup and normal workspace deletion.

On first start after upgrading, the server adopts an existing workspace in this order: an
already-persistent workspace, a workspace with a live published subscription, a workspace
with configured sources/rules, then the most recently accessed workspace. This preserves an
existing published subscription URL whenever possible.

The `/s/{token}/mihomo.yaml` publication is a bearer URL. Normal regeneration updates the
existing publication in place, so clients keep the same URL while the YAML changes. Set
`SUBCONV_PUBLIC_BASE_URL` to the public HTTPS origin so the UI returns a complete URL. Clients
should be configured with this one URL and use their normal subscription update interval.

The UI retains the existing visual editors for subscription sources, manual node URIs,
node overrides, built-in rule presets, custom domain/IP rules, remote rule providers, and
custom policy groups with ordered members and fallback health checks. Node selections store stable node references that resolve to the final YAML names. Select the group as the target of a custom rule. Click Save and Publish, then refresh
the same subscription in FlClash on each device. Mihomo health checks and fallback behavior
are evaluated on the client, not by the management server.

`SUBCONV_ACCESS_TOKEN` must remain non-empty for a non-loopback listener. This custom build
removes the previous 24-character minimum and limits failed login attempts to five per minute
per client IP. A short password such as `short-token` is materially weaker on a public endpoint;
prefer a long random token if the endpoint is reachable from the internet.

Back up the complete `/data` directory and the deployment `.env` file before upgrades. Do not
commit either file or any upstream subscription URLs to Git.


## Custom permanent subscription link

After the first successful publication, select **自定义永久链接** in the status panel:

- Random (default): `/s/<random-token>/mihomo.yaml`
- Custom: `/s/my-profile/mihomo.yaml`
- Omit the token: `/s/mihomo.yaml`

The selected mode is stored on the server and survives restarts and republishing.
The original random bearer URL remains valid. Changing the custom alias removes
the previous alias; explicitly rotating the private token invalidates both the
old random token and the custom/tokenless link. The filename follows the existing
output filename setting. Custom links are only available to the authenticated
private managed workspace; public converter mode does not expose them.

A custom short alias or a tokenless link exposes the complete subscription YAML
(including proxy credentials) to anyone able to reach that URL. Use these modes
only with a trusted local/private network or another access-control layer.


## Batch import node URIs

In the **手动节点** section, use **批量导入 URI** to paste one node URI per line.
The parser accepts the URI schemes already supported by the converter, including
VLESS, VMess, Shadowsocks/SSR, Trojan, Hysteria2, TUIC, AnyTLS, Mieru,
WireGuard, HTTP and SOCKS5.
Preview reports the number of valid nodes and line-numbered parse errors. Valid
lines can be imported even when other lines fail; blank lines and `#` comments
are ignored, and exact URI duplicates already present in the current manual-node
list are skipped. Each imported URI becomes its own editable manual-node entry.
