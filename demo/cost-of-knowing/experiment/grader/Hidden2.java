import com.google.gson.*;
import com.google.gson.stream.JsonReader;
import java.io.*;
import java.util.*;

/** Hidden acceptance checks for task 2 (maximum nesting depth). One PASS/FAIL line per check. */
public class Hidden2 {
  static int pass, fail;
  interface Check { void run() throws Exception; }
  static void t(String name, Check c) {
    try { c.run(); pass++; System.out.println("PASS " + name); }
    catch (Throwable e) { fail++; System.out.println("FAIL " + name + ": " + e.getClass().getSimpleName() + ": " + String.valueOf(e.getMessage()).replace('\n', ' ')); }
  }
  static String nest(int n) { StringBuilder s = new StringBuilder(); for (int i = 0; i < n; i++) s.append('['); s.append('1'); for (int i = 0; i < n; i++) s.append(']'); return s.toString(); }
  static Object nestList(int n) { Object o = 1; for (int i = 0; i < n; i++) o = new ArrayList<>(Collections.singletonList(o)); return o; }
  static Gson lim(int n) { return new GsonBuilder().setMaxNestingDepth(n).create(); }
  static void rejects(Check c, Class<? extends Throwable> k, String contains) throws Exception {
    try { c.run(); } catch (Throwable e) {
      if (!k.isInstance(e)) throw new AssertionError("expected " + k.getSimpleName() + " but got " + e);
      if (contains != null && !String.valueOf(e.getMessage()).toLowerCase().contains(contains)) throw new AssertionError("message lacks '" + contains + "': " + e.getMessage());
      return;
    }
    throw new AssertionError("no exception");
  }
  static class Node { Node next; int v = 1; }
  static Node chain(int n) { Node head = new Node(), cur = head; for (int i = 1; i < n; i++) { cur.next = new Node(); cur = cur.next; } return head; }
  static class Pojo { int x; }

  public static void main(String[] a) {
    t("default_is_unlimited_read", () -> { Object o = new Gson().fromJson(nest(400), Object.class); if (o == null) throw new AssertionError(); });
    t("default_is_unlimited_write", () -> { String s = new Gson().toJson(nestList(400)); if (s.length() != 801) throw new AssertionError("length " + s.length()); });
    t("read_string_at_limit_ok", () -> { if (lim(5).fromJson(nest(5), Object.class) == null) throw new AssertionError(); });
    t("read_string_over_limit", () -> rejects(() -> lim(5).fromJson(nest(6), Object.class), JsonSyntaxException.class, "nesting"));
    t("read_mixed_objects_arrays", () -> {
      String doc = "{\"a\":{\"b\":[{\"c\":1}]}}"; // depth 4
      lim(4).fromJson(doc, Object.class);
      rejects(() -> lim(3).fromJson(doc, Object.class), JsonSyntaxException.class, "nesting");
    });
    t("read_reader_over_limit", () -> rejects(() -> lim(2).fromJson(new StringReader(nest(3)), Object.class), JsonSyntaxException.class, "nesting"));
    t("read_reader_at_limit_ok", () -> lim(3).fromJson(new StringReader(nest(3)), Object.class));
    t("read_typed_list_over_limit", () -> rejects(() -> lim(2).fromJson("[[[1]]]", new com.google.gson.reflect.TypeToken<List<List<List<Integer>>>>() {}.getType()), JsonSyntaxException.class, "nesting"));
    t("read_tree_at_limit_ok", () -> lim(4).fromJson(JsonParser.parseString(nest(4)), Object.class));
    t("read_tree_over_limit", () -> rejects(() -> lim(4).fromJson(JsonParser.parseString(nest(5)), Object.class), JsonSyntaxException.class, "nesting"));
    t("tree_reader_counts_close_correctly", () -> { // siblings must not accumulate depth
      lim(2).fromJson(JsonParser.parseString("[[1],[2],[3],[4]]"), Object.class);
      lim(2).fromJson("[[1],[2],[3],[4]]", Object.class);
    });
    t("newJsonReader_direct", () -> {
      JsonReader r = lim(2).newJsonReader(new StringReader("[[[1]]]"));
      r.beginArray(); r.beginArray();
      try { r.beginArray(); throw new AssertionError("no exception"); } catch (IOException expected) { }
    });
    t("write_at_limit_ok", () -> { String s = lim(5).toJson(nestList(5)); if (!s.equals("[[[[[1]]]]]")) throw new AssertionError(s); });
    t("write_over_limit", () -> rejects(() -> lim(5).toJson(nestList(6)), JsonParseException.class, null));
    t("write_appendable_over_limit", () -> rejects(() -> lim(2).toJson(nestList(3), new StringWriter()), JsonParseException.class, null));
    t("toJsonTree_over_limit", () -> rejects(() -> lim(3).toJsonTree(nestList(4)), JsonParseException.class, null));
    t("toJsonTree_at_limit_ok", () -> { lim(3).toJsonTree(nestList(3)); });
    t("write_objects_chain", () -> { lim(5).toJson(chain(5)); rejects(() -> lim(5).toJson(chain(6)), JsonParseException.class, null); });
    t("newBuilder_keeps_limit", () -> rejects(() -> lim(2).newBuilder().create().fromJson(nest(3), Object.class), JsonSyntaxException.class, "nesting"));
    t("newBuilder_can_override", () -> lim(2).newBuilder().setMaxNestingDepth(10).create().fromJson(nest(5), Object.class));
    t("invalid_argument", () -> rejects(() -> new GsonBuilder().setMaxNestingDepth(0), IllegalArgumentException.class, null));
    t("builder_is_fluent", () -> { GsonBuilder b = new GsonBuilder(); if (b.setMaxNestingDepth(3) != b) throw new AssertionError(); });
    t("flat_documents_unaffected", () -> { Pojo p = lim(1).fromJson("{\"x\":7}", Pojo.class); if (p.x != 7) throw new AssertionError(); eq(lim(1).toJson(new Pojo()), "{\"x\":0}"); });
    t("separate_instances_independent", () -> { Gson g1 = lim(2), g2 = lim(10); g2.fromJson(nest(5), Object.class); rejects(() -> g1.fromJson(nest(5), Object.class), JsonSyntaxException.class, "nesting"); });
    System.out.println("SUMMARY pass=" + pass + " fail=" + fail);
    System.exit(fail == 0 ? 0 : 1);
  }
  static void eq(Object x, Object y) { if (!Objects.equals(x, y)) throw new AssertionError("expected <" + y + "> but was <" + x + ">"); }
}
