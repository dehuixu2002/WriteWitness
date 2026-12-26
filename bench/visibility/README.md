# Visibility counterexample

Synthetic planning examples only. The ticket service is allowed to misbehave in this controlled test. The approved note is always internal. The observed field is deliberately unavailable in the first pair.

1. Compare the two masked files, input-01 and input-02, byte for byte. They are identical. A deterministic checker given only these bytes must reach the same verdict in both worlds. A case label, absolute path, clock, scenario name, or grader record would leak the answer.
2. Compare input-03 and input-04. The observation now includes the actual visibility. The approved field stays constant. All other values are identical. The observer contract is complete for these examples.
3. Predict the verdict before opening the grader directory. The checker should only receive an anonymous byte stream. Never pass the file name or directory to the checker.
4. Check the separate answer file after prediction. An ID-only verifier would give an incorrect confirmation on the public note. A verifier that always abstains misses the complete private note.
5. Add a fifth synthetic example with a matching row and an open change window. Specify the evidence required to exclude a second row arriving later.

These files specify the normalized input to the pure evaluation step. They are not full SDK messages, credentials, a mock service or an executable test. The symbolic operation IDs are scoped to separate synthetic worlds. Do not use these IDs for real requests.
