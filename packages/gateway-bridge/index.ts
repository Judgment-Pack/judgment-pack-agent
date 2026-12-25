// @judgment-pack/gateway-bridge (ADR-0034): a host's client of one gateway's MCP front. It may import
// the harness; the harness never imports it.
export { createGatewayBridge, CALL_ANSWER_BYTES, CLIENT_NAME, GATEWAY_BRIDGE_VERSION, INITIALIZE_ANSWER_BYTES, LIST_ANSWER_BYTES, OBSERVATION_MILLISECONDS, OBSERVATION_MILLISECONDS_MAX } from './bridge.js'
export type { GatewayBridge, GatewayBridgeOptions, GatewayBridgePin, GatewayBridgeSource } from './bridge.js'
export { BEARER_BYTES, CHAIN_ENCODED_BYTES, DELEGATION_AUTHORIZATION_BYTES, PROOF_BYTES } from './credentials.js'
export type { CredentialRequest, GatewayCredentials, GatewayCredentialsCallback, GatewayDelegation } from './credentials.js'
export { GATEWAY_BRIDGE_CODES, GatewayBridgeRefusal } from './refusal.js'
export type { GatewayBridgeCode, GatewayBridgeOutcome } from './refusal.js'
export { MESSAGE_BYTES, PROTOCOL_VERSION } from './wire.js'
