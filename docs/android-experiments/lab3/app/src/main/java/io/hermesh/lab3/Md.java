package io.hermesh.lab3;

import java.nio.ByteBuffer;
import java.nio.ByteOrder;
import java.nio.charset.StandardCharsets;
import java.util.ArrayList;
import java.util.Arrays;

// R2: the same parse (swift-cmark, the options swift-markdown uses), its tree brought to Java three ways.
final class Md {
    static final class Node { int type, extra; String literal, second; ArrayList<Node> kids = new ArrayList<>(0); }

    static native int parseOnly(byte[] src);
    static native byte[] parseBinary(byte[] src);
    static native void parseCallbacks(byte[] src, Builder b);
    static native long parse(byte[] src);
    static native void free(long n);
    static native long firstChild(long n);
    static native long next(long n);
    static native int type(long n);
    static native int extra(long n);
    static native byte[] literal(long n);
    static native byte[] second(long n);

    static String str(ByteBuffer b) { int n = b.getInt(); if (n < 0) return null; String s = new String(b.array(), b.position(), n, StandardCharsets.UTF_8); b.position(b.position() + n); return s; }
    static Node read(ByteBuffer b) {
        Node n = new Node(); n.type = b.getInt(); n.extra = b.getInt(); n.literal = str(b); n.second = str(b);
        int kids = b.getInt(); n.kids.ensureCapacity(kids);
        for (int i = 0; i < kids; i++) n.kids.add(read(b));
        return n;
    }
    static Node viaBinary(byte[] src) { return read(ByteBuffer.wrap(parseBinary(src)).order(ByteOrder.LITTLE_ENDIAN)); }

    static final class Builder {
        final ArrayList<Node> stack = new ArrayList<>(); Node root;
        void enter(int type, int extra, byte[] lit, byte[] sec) {
            Node n = new Node(); n.type = type; n.extra = extra;
            if (lit != null) n.literal = new String(lit, StandardCharsets.UTF_8);
            if (sec != null) n.second = new String(sec, StandardCharsets.UTF_8);
            if (stack.isEmpty()) root = n; else stack.get(stack.size() - 1).kids.add(n);
            stack.add(n);
        }
        void leave() { stack.remove(stack.size() - 1); }
    }
    static Node viaCallbacks(byte[] src) { Builder b = new Builder(); parseCallbacks(src, b); return b.root; }

    static Node copy(long h) {
        Node n = new Node(); n.type = type(h); n.extra = extra(h);
        byte[] l = literal(h), s = second(h);
        if (l != null) n.literal = new String(l, StandardCharsets.UTF_8);
        if (s != null) n.second = new String(s, StandardCharsets.UTF_8);
        for (long k = firstChild(h); k != 0; k = next(k)) n.kids.add(copy(k));
        return n;
    }
    static Node viaHandles(byte[] src) { long h = parse(src); try { return copy(h); } finally { free(h); } }

    static final org.commonmark.parser.Parser JAVA = org.commonmark.parser.Parser.builder().extensions(Arrays.asList(
        org.commonmark.ext.gfm.tables.TablesExtension.create(), org.commonmark.ext.gfm.strikethrough.StrikethroughExtension.create(), org.commonmark.ext.task.list.items.TaskListItemsExtension.create())).build();

    static void dump(Node n, StringBuilder sb) { sb.append(n.type).append(':').append(n.extra).append(':').append(n.literal).append(':').append(n.second).append('('); for (Node k : n.kids) dump(k, sb); sb.append(')'); }
    static int nodes(Node n) { int c = 1; for (Node k : n.kids) c += nodes(k); return c; }

    interface Way { Object run(byte[] src); }

    static String doc(int reps) {
        StringBuilder sb = new StringBuilder();
        for (int i = 0; i < reps; i++) sb.append("## 第 ").append(i).append(" 节 Section\n\n这是一段 **加粗** 和 *斜体* 的文字，带 `行内代码`、[链接](https://hermesh.io/docs?a=1) 和 emoji 😀🚀，\"smart quotes\" -- dashes... 再接一句比较长的话，让这一段有两三行那么长，接近真实回复里的段落。\n\n")
            .append("- 列表项一，带 ~~删除线~~\n- [x] 已完成的任务\n- [ ] 未完成的任务\n  1. 嵌套的有序项\n  2. 第二项\n\n")
            .append("```go\nfunc main() {\n\tfmt.Println(\"你好\", ").append(i).append(")\n}\n```\n\n")
            .append("| 文件 | 改动 | 说明 |\n|---|:---:|---:|\n| a.go | 新增 | 入口 |\n| b.go | 修改 | 修了 `nil` |\n\n> 引用的一段话。\n\n");
        return sb.toString();
    }

    static void run() {
        System.loadLibrary("mdjni");
        String[] names = {"parse only (no tree in Java)", "one buffer", "callback per node", "JNI call per node (handles)", "commonmark-java (pure Java, other parser)"};
        Way[] ways = {Md::parseOnly, Md::viaBinary, Md::viaCallbacks, Md::viaHandles, s -> JAVA.parse(new String(s, StandardCharsets.UTF_8))};
        // The three ways give the same tree.
        byte[] check = doc(3).getBytes(StandardCharsets.UTF_8);
        StringBuilder a = new StringBuilder(), b = new StringBuilder(), c = new StringBuilder();
        dump(viaBinary(check), a); dump(viaCallbacks(check), b); dump(viaHandles(check), c);
        MainActivity.log("MD same tree: buffer==callbacks " + a.toString().equals(b.toString()) + ", buffer==handles " + a.toString().equals(c.toString()) + ", nodes " + nodes(viaBinary(check)));
        for (int reps : new int[] {1, 8, 120}) {
            byte[] src = doc(reps).getBytes(StandardCharsets.UTF_8);
            int n = reps == 120 ? 30 : 300;
            for (int w = 0; w < ways.length; w++) {
                for (int i = 0; i < n / 3; i++) ways[w].run(src); // warm
                long[] ns = new long[n];
                for (int i = 0; i < n; i++) { long t = System.nanoTime(); ways[w].run(src); ns[i] = System.nanoTime() - t; }
                Arrays.sort(ns);
                MainActivity.log(String.format("MD bytes=%d nodes=%d way=%-42s p50_us=%d p95_us=%d", src.length, parseOnly(src), names[w], ns[n / 2] / 1000, ns[(int) (n * 0.95)] / 1000));
            }
        }
        // A reply streaming in: the growing text parsed again every 48 bytes, up to 6 KiB.
        byte[] full = doc(8).getBytes(StandardCharsets.UTF_8);
        String text = new String(full, StandardCharsets.UTF_8);
        for (int w = 0; w < ways.length; w++) {
            long total = 0, worst = 0; int parses = 0;
            for (int round = 0; round < 3; round++) for (int end = 40; end < text.length(); end += 40) {
                byte[] part = text.substring(0, end).getBytes(StandardCharsets.UTF_8);
                long t = System.nanoTime(); ways[w].run(part); long d = System.nanoTime() - t;
                if (round > 0) { total += d; worst = Math.max(worst, d); parses++; }
            }
            MainActivity.log(String.format("MD streaming to %d bytes way=%-42s parses=%d mean_us=%d worst_us=%d", full.length, names[w], parses, total / parses / 1000, worst / 1000));
        }
    }
}
