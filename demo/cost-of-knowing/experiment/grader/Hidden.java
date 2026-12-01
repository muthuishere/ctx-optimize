import com.google.gson.*;
import com.google.gson.reflect.TypeToken;
import com.google.gson.stream.JsonReader;
import java.io.StringReader;
import java.math.BigDecimal;
import java.util.*;

/** Hidden acceptance checks for the LONG_OR_BIG_DECIMAL task. Prints one PASS/FAIL line per check. No test framework. */
public class Hidden {
  static int pass, fail;
  interface Check { void run() throws Exception; }
  static void t(String name, Check c) {
    try { c.run(); pass++; System.out.println("PASS " + name); }
    catch (Throwable e) { fail++; System.out.println("FAIL " + name + ": " + e.getClass().getSimpleName() + ": " + String.valueOf(e.getMessage()).replace('\n', ' ')); }
  }
  static void eq(Object a, Object b) { if (!Objects.equals(a, b)) throw new AssertionError("expected <" + b + "> but was <" + a + ">"); }
  static void isLong(Object o, long v) { if (!(o instanceof Long) || (Long) o != v) throw new AssertionError("expected Long " + v + " but was " + (o == null ? null : o.getClass().getSimpleName() + " " + o)); }
  static void isBd(Object o, String v) {
    if (!(o instanceof BigDecimal)) throw new AssertionError("expected BigDecimal " + v + " but was " + (o == null ? null : o.getClass().getSimpleName() + " " + o));
    if (!o.toString().equals(new BigDecimal(v).toString())) throw new AssertionError("expected BigDecimal " + new BigDecimal(v) + " but was " + o);
  }
  static ToNumberStrategy policy() { return ToNumberPolicy.valueOf("LONG_OR_BIG_DECIMAL"); }
  static class Holder { Number n; Number m; }

  public static void main(String[] a) {
    t("policy_exists_and_five_constants", () -> { policy(); eq(ToNumberPolicy.values().length, 5); });
    t("object_list_mixed", () -> {
      Gson g = new GsonBuilder().setObjectToNumberStrategy(policy()).create();
      List<?> l = (List<?>) g.fromJson("[1,-7,2.5,1.0,9223372036854775807,9223372036854775808,1e400,12345678901234567890.123]", Object.class);
      isLong(l.get(0), 1); isLong(l.get(1), -7); isBd(l.get(2), "2.5"); isBd(l.get(3), "1.0");
      isLong(l.get(4), Long.MAX_VALUE); isBd(l.get(5), "9223372036854775808"); isBd(l.get(6), "1e400"); isBd(l.get(7), "12345678901234567890.123");
    });
    t("negative_long_min", () -> {
      Gson g = new GsonBuilder().setObjectToNumberStrategy(policy()).create();
      isLong(g.fromJson("-9223372036854775808", Object.class), Long.MIN_VALUE);
      isBd(g.fromJson("-9223372036854775809", Object.class), "-9223372036854775809");
    });
    t("number_fields", () -> {
      Gson g = new GsonBuilder().setNumberToNumberStrategy(policy()).create();
      Holder h = g.fromJson("{\"n\":12,\"m\":0.5}", Holder.class);
      isLong(h.n, 12); isBd(h.m, "0.5");
    });
    t("map_nested_values", () -> {
      Gson g = new GsonBuilder().setObjectToNumberStrategy(policy()).create();
      Map<String, Object> m = g.fromJson("{\"a\":1,\"b\":{\"c\":2.5}}", new TypeToken<Map<String, Object>>() {}.getType());
      isLong(m.get("a"), 1); isBd(((Map<?, ?>) m.get("b")).get("c"), "2.5");
    });
    t("tree_reader_object", () -> {
      Gson g = new GsonBuilder().setObjectToNumberStrategy(policy()).create();
      List<?> l = (List<?>) g.fromJson(JsonParser.parseString("[1,2.5,9223372036854775808]"), Object.class);
      isLong(l.get(0), 1); isBd(l.get(1), "2.5"); isBd(l.get(2), "9223372036854775808");
    });
    t("tree_reader_number_field", () -> {
      Gson g = new GsonBuilder().setNumberToNumberStrategy(policy()).create();
      Holder h = g.fromJson(JsonParser.parseString("{\"n\":7,\"m\":1e3}"), Holder.class);
      isLong(h.n, 7); isBd(h.m, "1e3");
    });
    for (String bad : new String[] {"NaN", "Infinity", "-Infinity"}) {
      t("nonfinite_direct_read_throws_" + bad, () -> {
        JsonReader r = new JsonReader(new StringReader("[" + bad + "]")); r.setStrictness(Strictness.LENIENT);
        r.beginArray();
        try { Object o = policy().readNumber(r); throw new AssertionError("no exception, got " + o); }
        catch (JsonParseException expected) { }
      });
      t("nonfinite_number_field_throws_" + bad, () -> {
        Gson g = new GsonBuilder().setNumberToNumberStrategy(policy()).create();
        JsonReader r = new JsonReader(new StringReader("{\"n\":" + bad + "}")); r.setStrictness(Strictness.LENIENT);
        try { Object o = g.fromJson(r, Holder.class); throw new AssertionError("no exception, got " + o); }
        catch (JsonParseException expected) { }
      });
    }
    t("roundtrip_text", () -> {
      Gson g = new GsonBuilder().setObjectToNumberStrategy(policy()).create();
      eq(g.toJson(g.fromJson("[1,2.5,1.0]", Object.class)), "[1,2.5,1.0]");
    });
    t("default_unchanged_double", () -> {
      Object o = new Gson().fromJson("[1]", Object.class);
      eq(((List<?>) o).get(0), 1.0);
    });
    t("long_or_double_unchanged", () -> {
      Gson g = new GsonBuilder().setObjectToNumberStrategy(ToNumberPolicy.LONG_OR_DOUBLE).create();
      List<?> l = (List<?>) g.fromJson("[1,2.5]", Object.class);
      isLong(l.get(0), 1); eq(l.get(1), 2.5);
    });
    t("big_decimal_unchanged", () -> {
      Gson g = new GsonBuilder().setObjectToNumberStrategy(ToNumberPolicy.BIG_DECIMAL).create();
      isBd(g.fromJson("1", Object.class), "1");
    });
    System.out.println("SUMMARY pass=" + pass + " fail=" + fail);
    System.exit(fail == 0 ? 0 : 1);
  }
}
