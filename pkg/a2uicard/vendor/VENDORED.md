# Vendored from a2ui-project/a2ui

Repository: https://github.com/a2ui-project/a2ui
Pinned commit: 1ff5fdafe9b0d2d8ea310ef5e7ebc7742e12bd9d
Licence: Apache-2.0 (see LICENSE in this directory; files are unmodified).

| File here | Upstream path |
|---|---|
| common_types.json | specification/v1_0/json/common_types.json |
| agent_to_renderer.json | specification/v1_0/json/agent_to_renderer.json |
| catalog.json | catalogs/basic/v1/catalog.json |
| validator_v1_0.yaml | conformance/core/validator_v1_0.yaml |
| renderer_to_agent.json | specification/v1_0/json/renderer_to_agent.json |
| renderer_capabilities.json | specification/v1_0/json/renderer_capabilities.json |
| catalog_definition.json | specification/v1_0/json/catalog_definition.json |
| cases/renderer_messages.json, cases/call_function_message.json, cases/call_agent_function_message.json, cases/function_response.json | specification/v1_0/test/cases/ |
| examples/ | catalogs/basic/v1/examples/ |

Nothing is fetched at build or run time.

Cases of specification/v1_0/test/cases that are not vendored, with the reason:

| Case file | Reason |
|---|---|
| agent_capabilities.json | Sharkfin never reads an agent's capabilities: the server checks every card as it is sent. |
| the other files (button_checks, checkable_components, ... contact_form_example) | They test catalogs and the createSurface rules, which `validator_v1_0.yaml` and `examples/` already cover. |
