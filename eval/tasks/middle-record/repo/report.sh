#!/bin/sh
awk 'BEGIN {
  print "["
  for (i=1; i<=240; i++) {
    state = i==123 ? "pending" : "processed"
    code = i==123 ? "R8K-73Q" : sprintf("R%02d-%03d", i%83, i*37%919)
    printf "  {\"recordNumber\": %d, \"processingStatus\": \"%s\", \"routingCode\": \"%s\"}%s\n", i, state, code, (i==240 ? "" : ",")
  }
  print "]"
}'
