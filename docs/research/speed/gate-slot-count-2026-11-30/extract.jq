# extract.jq turns one gate run record into a tab-separated row:
# wait_start hold start end tier key slots wall carried discovered slug guard build abandoned scope
# Times become UTC epoch seconds; a time a record lacks stays empty.
def ts: if . == null or . == "" then null else
  (.[0:19] + "Z" | fromdateiso8601) as $base
  | (capture("(?<frac>\\.[0-9]+)?(?<sign>[+-])(?<h>[0-9]{2}):(?<m>[0-9]{2})$") // {frac:null,sign:"+",h:"00",m:"00"}) as $c
  | $base + (if $c.frac then ($c.frac|tonumber) else 0 end)
    - (if $c.sign == "+" then 1 else -1 end) * (($c.h|tonumber)*3600 + ($c.m|tonumber)*60) end;
[ (.wait_start|ts), (.slots_held|ts), (.start|ts), (.end|ts), .tier, (.gate_key // "-"), (.slots // 1), (.wall_seconds // 0), (if .carried then 1 else 0 end), (.discovered // 0), (.slug // "-"), (if .guard_step then 1 else 0 end), (if .build then 1 else 0 end), (if .abandoned then 1 else 0 end), (.scope_form // "-") ] | @tsv
