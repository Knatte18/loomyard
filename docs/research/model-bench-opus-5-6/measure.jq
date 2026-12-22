# measure.jq reads one session transcript, given with --slurp, and prints its speed, token and cost figures.
#
# The task prompt is the last text the user side sends before the first tool call that is not a skill load.
# A model call is one message id: it starts at the last record before its first block that is not of the model,
# and it ends at its last block.
# Usage is taken once per message id, from the record with the most output tokens.
# Prices are dollars per million tokens, given with --argjson price '{"in":4,"w5m":5,"w1h":8,"read":0.2,"out":20}'.

def seconds: (.[0:19] + "Z" | fromdateiso8601) + ("0." + (.[20:-1]) | tonumber);
def round1: . * 10 | round / 10;

[.[] | select(.timestamp != null and (.type == "user" or .type == "assistant"))
     | {t: (.timestamp | seconds), type, id: .message.id, model: .message.model, usage: .message.usage,
        tools: [.message.content | arrays | .[] | select(.type == "tool_use") | .name],
        results: [.message.content | arrays | .[] | select(.type == "tool_result")] | length}] as $r
| [$r[] | select(.type == "assistant" and (.tools | length) > 0 and (.tools | all(. != "Skill")))][0].t as $firstTool
| ([$r[] | select(.type == "user" and .results == 0 and .t <= $firstTool)] | last | .t) as $prompt
| [$r | to_entries | group_by(.value.id // "none")[] | select(.[0].value.type == "assistant")
     | (.[0].key) as $k
     | {start: ([$r[:$k][] | select(.type != "assistant") | .t] | max), end: ([.[].value.t] | max),
        model: .[0].value.model, usage: ([.[].value.usage] | max_by(.output_tokens))}] as $calls
| ($calls | map(select(.model != "<synthetic>"))) as $calls
| ($calls | map(.usage)) as $u
| {models: ($calls | map(.model) | unique),
   wall_from_prompt_s: (([$calls[].end] | max) - $prompt | round1),
   wall_with_skill_load_s: (([$calls[].end] | max) - $r[0].t | round1),
   first_tool_call_s: ($firstTool - $prompt | round1),
   model_time_s: ([$calls[] | .end - .start] | add | round1),
   calls: ($calls | length),
   tool_calls: ([$r[].tools[]] | length),
   input: ([$u[].input_tokens] | add),
   write_5m: ([$u[].cache_creation.ephemeral_5m_input_tokens // 0] | add),
   write_1h: ([$u[].cache_creation.ephemeral_1h_input_tokens // 0] | add),
   cache_read: ([$u[].cache_read_input_tokens] | add),
   output: ([$u[].output_tokens] | add),
   thinking: ([$u[].output_tokens_details.thinking_tokens // 0] | add),
   largest_context: ([$u[] | .input_tokens + .cache_creation_input_tokens + .cache_read_input_tokens] | max)}
| . + {output_per_s: (.output / .model_time_s | round1),
       dollars_listed_1h: ((.input * $price.in + (.write_5m + .write_1h) * $price.w1h + .cache_read * $price.read + .output * $price.out) / 1e6 * 100 | round / 100),
       dollars_by_ttl: ((.input * $price.in + .write_5m * $price.w5m + .write_1h * $price.w1h + .cache_read * $price.read + .output * $price.out) / 1e6 * 100 | round / 100)}
