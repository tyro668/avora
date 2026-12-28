"""Request shapes of the in-process client (spec/openapi.yaml ChatRequest and
MessagesRequest). Pass them as keyword arguments, e.g.
``client.chat.completions.create(**req)``; tests/test_types.py keeps the keys
in step with the spec."""
from __future__ import annotations

from typing import Dict, List, Literal, NoReturn, Optional, TypedDict, Union


class _TextFormat(TypedDict):
    type: Literal["text"]


class _DisabledThinking(TypedDict):
    type: Literal["disabled"]


class ChatRequest(TypedDict, total=False):
    model: str
    messages: List[dict]
    tools: List[dict]
    tool_choice: Union[str, dict]
    stream: bool
    max_tokens: int
    max_completion_tokens: int  # newer OpenAI alias of max_tokens
    temperature: float
    top_p: float
    stop: Union[str, List[str]]  # up to 4
    n: Literal[1]
    # Neutral defaults only (§16.5); modalities must be exactly ["text"].
    response_format: Optional[_TextFormat]
    logprobs: Optional[Literal[False]]
    presence_penalty: Optional[Literal[0]]
    frequency_penalty: Optional[Literal[0]]
    logit_bias: Optional[Dict[str, NoReturn]]
    modalities: Optional[List[Literal["text"]]]
    # Unsupported controls: omit or send None.
    seed: None
    parallel_tool_calls: None
    top_logprobs: None
    reasoning_effort: None
    prediction: None
    audio: None
    lmbp_e2ee: str  # sealed request; messages/tools must then be absent


class MessagesRequest(TypedDict, total=False):
    model: str
    max_tokens: int
    stream: bool
    temperature: float
    top_p: float
    stop_sequences: List[str]  # up to 4
    # Unsupported controls: omit, disable thinking, or send None.
    thinking: Optional[_DisabledThinking]
    top_k: None
    container: None
    output_format: None
    output_config: None
    system: Union[str, List[dict]]
    messages: List[dict]
    tools: List[dict]
    tool_choice: dict
