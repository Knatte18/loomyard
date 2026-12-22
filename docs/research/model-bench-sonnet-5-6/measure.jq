# measure.jq prints one JSON object of speed, token and cost figures for one session or fork transcript.
# Run it as: jq -n -c -f measure.jq --arg name <name> --arg from <ISO time or ""> --argjson skip '<ids>' <transcript.jsonl>
# The skip array names message ids to leave out: a fork's transcript opens with its parent's message, counted there.
# A non-empty from drops every line before that time, such as the turn that only loads skills.
# Messages are deduplicated by id, since a transcript repeats one message's usage on each of its content blocks.
# Field dollars prices every cache write at the one-hour rate; dollars_by_ttl prices a five-minute write at its own rate.
# A call's own time runs from the last request or tool result before its first block to its last block.

def seconds: (.[0:19] + "Z" | fromdateiso8601) + ("0" + .[19:-1] | tonumber);

[inputs | select(.timestamp != null) | select($from == "" or .timestamp >= $from)
 | select(.message.id == null or (.message.id | IN($skip[]) | not))] as $lines
| [$lines[] | select(.type == "assistant" and .message.id != null)] as $assistant
| [$lines[] | select(.type == "user" or .type == "api-request") | .timestamp | seconds] as $starts
| [$assistant
   | group_by(.message.id)[]
   | (map(.timestamp | seconds)) as $times
   | ($times | min) as $first
   | { id: .[0].message.id,
       model: .[0].message.model,
       effort: .[0].effort,
       first: $first,
       last: ($times | max),
       start: (([$starts[] | select(. <= $first)] | max) // $first),
       usage: (map(.message.usage) | max_by(.output_tokens)) }
   | . + {context: (.usage.input_tokens + .usage.cache_creation_input_tokens + .usage.cache_read_input_tokens)}]
  | sort_by(.first) as $calls
| ([$calls[].usage.input_tokens] | add) as $input
| ([$calls[].usage.cache_creation_input_tokens] | add) as $write
| ([$calls[].usage.cache_creation.ephemeral_5m_input_tokens // 0] | add) as $write5m
| ([$calls[].usage.cache_read_input_tokens] | add) as $read
| ([$calls[].usage.output_tokens] | add) as $output
| ([$calls[] | .last - .start] | add) as $own
| ([$lines[].timestamp | seconds] | min) as $begin
| ([$assistant[] | select(any(.message.content[]?; .type == "tool_use")) | .timestamp | seconds] | min) as $tool
| { name: $name,
    models: ([$calls[].model] | unique),
    efforts: ([$calls[].effort] | unique),
    start: ([$lines[].timestamp] | min),
    end: ([$assistant[].timestamp] | max),
    wall_s: (($calls | map(.last) | max) - $begin | . * 10 | round / 10),
    first_tool_s: (if $tool == null then null else ($tool - $begin) * 10 | round / 10 end),
    own_s: ($own * 10 | round / 10),
    output_per_own_s: ($output / $own * 10 | round / 10),
    output_per_wall_s: ($output / (($calls | map(.last) | max) - $begin) * 10 | round / 10),
    calls: ($calls | length),
    tool_uses: ([$assistant[].message.content[]? | select(.type == "tool_use") | .id] | unique | length),
    input: $input,
    cache_write: $write,
    cache_write_5m: $write5m,
    cache_read: $read,
    output: $output,
    thinking: ([$calls[].usage.output_tokens_details.thinking_tokens // 0] | add),
    largest_context: ([$calls[].context] | max),
    dollars: (($input * 2 + $write * 4 + $read * 0.10 + $output * 10) / 1000000 * 1000 | round / 1000),
    dollars_by_ttl: (($input * 2 + $write5m * 2.5 + ($write - $write5m) * 4 + $read * 0.10 + $output * 10) / 1000000 * 1000 | round / 1000) }
