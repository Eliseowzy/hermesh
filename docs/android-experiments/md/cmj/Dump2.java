// commonmark-java (the copy inside JDK 25, with its GFM tables extension), printed in the same tree format.
import org.commonmark.node.*;
import org.commonmark.parser.Parser;
import org.commonmark.ext.gfm.tables.*;
import org.commonmark.ext.gfm.strikethrough.*; import org.commonmark.ext.task.list.items.*;
import java.nio.charset.StandardCharsets; import java.nio.file.*; import java.util.*;
public class Dump2 {
  static StringBuilder sb = new StringBuilder();
  static void esc(String s) { sb.append('"'); if (s != null) for (int i = 0; i < s.length(); i++) { char c = s.charAt(i); if (c == '"' || c == '\\') sb.append('\\').append(c); else if (c == '\n') sb.append("\\n"); else if (c == '\r') sb.append("\\r"); else if (c == '\t') sb.append("\\t"); else if (c < 0x20) sb.append(String.format("\\u%04x", (int) c)); else sb.append(c); } sb.append('"'); }
  static void kids(Node n) { Node c = n.getFirstChild(); if (c == null) return; int mark = sb.length(); sb.append('('); int k = 0; for (; c != null; c = c.getNext()) { int before = sb.length(); if (k > 0) sb.append(','); int b2 = sb.length(); dump(c); if (sb.length() == b2) sb.setLength(before); else k++; } if (k == 0) sb.setLength(mark); else sb.append(')'); }
  static void dump(Node n) {
    if (n instanceof Document) { sb.append("document"); kids(n); }
    else if (n instanceof Heading h) { sb.append("heading[").append(h.getLevel()).append(']'); kids(n); }
    else if (n instanceof Paragraph) { sb.append("paragraph"); kids(n); }
    else if (n instanceof BlockQuote) { sb.append("block_quote"); kids(n); }
    else if (n instanceof BulletList) { sb.append("list[b]"); kids(n); }
    else if (n instanceof OrderedList o) { Object st; try { st = o.getClass().getMethod("getMarkerStartNumber").invoke(o); } catch (Exception e) { try { st = o.getClass().getMethod("getStartNumber").invoke(o); } catch (Exception e2) { st = "?"; } } sb.append("list[o,").append(st).append(']'); kids(n); }
    else if (n instanceof ListItem) { if (n.getFirstChild() instanceof TaskListItemMarker m) { sb.append("tasklist[").append(m.isChecked() ? 1 : 0).append(']'); } else sb.append("item"); kids(n); }
    else if (n instanceof TaskListItemMarker) { }
    else if (n instanceof Strikethrough) { sb.append("strikethrough"); kids(n); }
    else if (n instanceof FencedCodeBlock f) { String info = f.getInfo() == null ? "" : f.getInfo().trim(); int sp = info.indexOf(' '); sb.append("code_block["); esc(sp < 0 ? info : info.substring(0, sp)); sb.append(','); esc(f.getLiteral()); sb.append(']'); }
    else if (n instanceof IndentedCodeBlock f) { sb.append("code_block[\"\","); esc(f.getLiteral()); sb.append(']'); }
    else if (n instanceof HtmlBlock h) { sb.append("html_block["); esc(h.getLiteral() + "\n"); sb.append(']'); }
    else if (n instanceof ThematicBreak) sb.append("thematic_break");
    else if (n instanceof Text t) { sb.append("text["); esc(t.getLiteral()); sb.append(']'); }
    else if (n instanceof SoftLineBreak) sb.append("softbreak");
    else if (n instanceof HardLineBreak) sb.append("linebreak");
    else if (n instanceof Code c) { sb.append("code["); esc(c.getLiteral()); sb.append(']'); }
    else if (n instanceof HtmlInline h) { sb.append("html_inline["); esc(h.getLiteral()); sb.append(']'); }
    else if (n instanceof Emphasis) { sb.append("emph"); kids(n); }
    else if (n instanceof StrongEmphasis) { sb.append("strong"); kids(n); }
    else if (n instanceof Link l) { sb.append("link["); esc(l.getDestination()); sb.append(']'); kids(n); }
    else if (n instanceof Image l) { sb.append("image["); esc(l.getDestination()); sb.append(']'); kids(n); }
    else if (n instanceof LinkReferenceDefinition) { }
    else if (n instanceof TableBlock) {
      StringBuilder al = new StringBuilder(); List<Node> rows = new ArrayList<>();
      for (Node part = n.getFirstChild(); part != null; part = part.getNext()) for (Node r = part.getFirstChild(); r != null; r = r.getNext()) rows.add(r);
      if (!rows.isEmpty()) for (Node c = rows.get(0).getFirstChild(); c != null; c = c.getNext()) { TableCell.Alignment a = ((TableCell) c).getAlignment(); al.append(a == null ? '-' : a == TableCell.Alignment.LEFT ? 'l' : a == TableCell.Alignment.CENTER ? 'c' : 'r'); }
      sb.append("table[").append(al).append("]("); for (int i = 0; i < rows.size(); i++) { if (i > 0) sb.append(','); sb.append(i == 0 ? "table_header" : "table_row"); kids(rows.get(i)); } sb.append(')');
    }
    else if (n instanceof TableCell) { sb.append("table_cell"); kids(n); }
    else { sb.append('?').append(n.getClass().getSimpleName()); kids(n); }
  }
  public static void main(String[] a) throws Exception {
    byte[] b = Files.readAllBytes(Path.of(a[0])); Parser parser = Parser.builder().extensions(List.of(TablesExtension.create(), StrikethroughExtension.create(), TaskListItemsExtension.create())).build(); int p = 0, count = 0;
    while (p < b.length) { int q = p; while (b[q] != 10) q++; int n = Integer.parseInt(new String(b, p + 4, q - p - 4)); String s = new String(b, q + 1, n, StandardCharsets.UTF_8); p = q + 1 + n + 1; dump(parser.parse(s)); sb.append('\n'); count++; }
    Files.writeString(Path.of(a[1]), sb.toString()); System.out.println("commonmark-java 0.33 " + count);
  }
}
