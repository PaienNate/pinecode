package config

// AgentDefaultLLMStreamIdleTimeoutMS is how long a streamed LLM response may
// send nothing after its first bytes before the stream is cut as stalled.
const AgentDefaultLLMStreamIdleTimeoutMS = 300000
