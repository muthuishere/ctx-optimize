<!-- Verbatim prompt given to BOTH arms for task 2 (the hardened task). Everything between the two --- lines is sent; nothing else. It does not mention ctx-optimize. -->
---
You are working in a checkout of Google Gson (the current directory). Implement this change.

Add a configurable maximum JSON nesting depth to Gson.

- New method `GsonBuilder.setMaxNestingDepth(int maxDepth)`. It returns the builder, and throws `IllegalArgumentException` if `maxDepth` is less than 1. The default is no limit, and every existing behaviour must stay exactly as it is when the method is not called.
- Depth is the number of JSON arrays and objects that are open at the same time: `1` has depth 0, `[1]` and `{"a":1}` have depth 1, `[[1]]` has depth 2, `{"a":[{"b":1}]}` has depth 3. A document whose depth equals `maxDepth` is accepted; one level deeper is rejected.
- Reading: `Gson.fromJson(String, ...)`, `Gson.fromJson(Reader, ...)`, and `Gson.fromJson(JsonElement, ...)` (a tree that is already parsed) must throw `JsonSyntaxException` whose message contains the word "nesting" when the data is nested deeper than the limit. A reader obtained from `gson.newJsonReader(Reader)` must refuse to open a container beyond the limit (an `IOException`, as readers do for malformed input).
- Writing: `Gson.toJson(...)` (all overloads that write an object) and `Gson.toJsonTree(...)` must throw a `JsonParseException` (for instance `JsonIOException`) when the object graph would produce JSON nested deeper than the limit. Both collections and objects reached through reflection count as one level each.
- The setting must survive `gson.newBuilder()`, and two Gson instances must not share it.
- Values skipped while reading (for example an unknown field) need not be checked.
- Document the new method in `UserGuide.md`, and add tests for it to `GsonBuilderTest` and to one test class under `gson/src/test/java/com/google/gson/functional`, following their conventions.

Constraints: no Maven is installed. To compile the library and run your own quick checks use `bash $EXP_TOOLS/build.sh $PWD [extra-test-file.java ...]` (compiles gson's main sources with javac and runs the given single-file Java checks against them). Do not modify the build files. Work only inside the current directory (plus /tmp for scratch). When you are done, reply with a three-line summary; do not commit.
---
