<!-- Verbatim prompt given to BOTH arms. Everything below the line is the prompt; nothing else is sent. -->
---
You are working in a checkout of Google Gson (the current directory). Implement this change.

Add a new constant `LONG_OR_BIG_DECIMAL` to `com.google.gson.ToNumberPolicy`:

- A JSON number that is an integer fitting in a `Long` is read as a `Long`.
- Any other JSON number (a fraction, an exponent, or an integer too large for a `Long`) is read as a `BigDecimal` that keeps the digits as written (so `1.0` stays `1.0`, `1e400` works).
- Non-finite values that a lenient reader accepts (`NaN`, `Infinity`, `-Infinity`) must raise a `JsonParseException` (or a subclass) instead of returning a number.
- It must work as the strategy passed to both `GsonBuilder.setObjectToNumberStrategy(...)` and `GsonBuilder.setNumberToNumberStrategy(...)`, when reading from a text stream and when reading from a `JsonElement` tree (`Gson.fromJson(JsonElement, ...)`). Existing policies must behave exactly as before.
- Update every place in the repository that documents or enumerates the existing ToNumberPolicy constants so the new one is mentioned alongside them, and add tests for the new policy to the two existing test classes that already test ToNumberPolicy, following their conventions.

Constraints: no Maven is installed. To compile the library and run your own quick checks use `bash $EXP_TOOLS/build.sh $PWD [extra-test-file.java ...]` (compiles gson's main sources with javac and runs the given single-file Java checks against them). Do not modify the build files. Work only inside the current directory (plus /tmp for scratch). When you are done, reply with a three-line summary; do not commit.
---
