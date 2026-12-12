package delphi;

import java.io.BufferedReader;
import java.io.InputStreamReader;
import java.io.PrintStream;
import java.nio.charset.StandardCharsets;
import java.sql.Connection;
import java.sql.DriverManager;
import java.sql.ResultSet;
import java.sql.Statement;
import java.util.ArrayList;
import java.util.HashMap;
import java.util.LinkedHashSet;
import java.util.List;
import java.util.Map;
import java.util.Set;
import java.util.function.Consumer;

import java.util.regex.Matcher;
import java.util.regex.Pattern;

import org.apache.calcite.plan.RelOptListener;
import org.apache.calcite.plan.RelOptPlanner;
import org.apache.calcite.rel.RelNode;
import org.apache.calcite.rel.RelRoot;
import org.apache.calcite.rel.convert.ConverterRule;
import org.apache.calcite.rel.core.Calc;
import org.apache.calcite.rel.core.Filter;
import org.apache.calcite.rel.core.TableScan;
import org.apache.calcite.rel.core.Values;
import org.apache.calcite.rex.RexNode;
import org.apache.calcite.runtime.Hook;

/**
 * Plans queries with Calcite for delphi. Standard input holds setup SQL,
 * a line "@@QUERIES", and then one query per line. For each query it prints
 * the chosen plan, one node per line with its condition written in column
 * names, a line "@@RULES", the planner rules that produced a node of the
 * chosen plan, a line "@@ROWS", the rows of the result with columns
 * joined by "|", and a line "@@END".
 *
 * <p>Tables are in-memory tables from calcite-server's DDL support.
 */
public final class Driver {
  /** Rule names, by the id of each node a rule produced. */
  private static final Map<Integer, String> producedBy = new HashMap<>();
  /** Rules that produced a node the planner chose, in the order chosen. */
  private static final Set<String> chosen = new LinkedHashSet<>();

  /** The plan the planner chose for the last query. */
  private static RelNode finalPlan;

  private static final RelOptListener listener = new RelOptListener() {
    @Override public void relEquivalenceFound(RelEquivalenceEvent event) {}
    @Override public void ruleAttempted(RuleAttemptedEvent event) {}
    @Override public void relDiscarded(RelDiscardedEvent event) {}

    @Override public void ruleProductionSucceeded(RuleProductionEvent event) {
      if (event.isBefore() || event.getRel() == null) {
        return;
      }
      // Converter rules only change a node's calling convention.
      if (event.getRuleCall().getRule() instanceof ConverterRule) {
        return;
      }
      producedBy.put(event.getRel().getId(), event.getRuleCall().getRule().toString());
    }

    @Override public void relChosen(RelChosenEvent event) {
      if (event.getRel() != null) {
        String rule = producedBy.get(event.getRel().getId());
        if (rule != null) {
          chosen.add(rule);
        }
      }
    }
  };

  public static void main(String[] args) throws Exception {
    PrintStream out = new PrintStream(System.out, true, StandardCharsets.UTF_8);
    BufferedReader in = new BufferedReader(new InputStreamReader(System.in, StandardCharsets.UTF_8));
    Connection conn = DriverManager.getConnection(
        "jdbc:calcite:parserFactory=org.apache.calcite.server.ServerDdlExecutor#PARSER_FACTORY;lex=JAVA;caseSensitive=false;conformance=LENIENT");
    Consumer<RelOptPlanner> addListener = planner -> planner.addListener(listener);
    Consumer<RelRoot> keepPlan = root -> finalPlan = root.rel;

    StringBuilder setup = new StringBuilder();
    for (String line; (line = in.readLine()) != null && !line.equals("@@QUERIES"); ) {
      setup.append(line).append('\n');
    }
    try (Statement st = conn.createStatement()) {
      for (String sql : splitStatements(setup.toString())) {
        st.execute(sql);
      }
    }

    try (Hook.Closeable hook = Hook.PLANNER.addThread(addListener);
         Hook.Closeable plans = Hook.PLAN_BEFORE_IMPLEMENTATION.addThread(keepPlan)) {
      for (String query; (query = in.readLine()) != null; ) {
        if (query.isBlank()) {
          continue;
        }
        producedBy.clear();
        chosen.clear();
        finalPlan = null;
        try (Statement st = conn.createStatement();
             ResultSet rs = st.executeQuery(query)) {
          // EXPLAIN stops before the hook that sees the chosen plan, so the
          // query runs, which also gives its result.
          List<String> rows = new ArrayList<>();
          int columns = rs.getMetaData().getColumnCount();
          while (rs.next()) {
            List<String> row = new ArrayList<>();
            for (int c = 1; c <= columns; c++) {
              row.add(String.valueOf(rs.getObject(c)));
            }
            rows.add(String.join("|", row));
          }
          print(out, finalPlan, 0);
          out.println("@@RULES");
          for (String rule : chosen) {
            out.println(rule);
          }
          out.println("@@ROWS");
          for (String row : rows) {
            out.println(row);
          }
        } catch (Exception e) {
          out.println("@@ERROR " + e.getMessage().replace('\n', ' '));
        }
        out.println("@@END");
      }
    }
  }

  private static final Pattern inputRef = Pattern.compile("\\$(\\d+)");

  /** Prints rel and its inputs, one per line, conditions in column names. */
  private static void print(PrintStream out, RelNode rel, int depth) {
    if (rel == null) {
      return;
    }
    StringBuilder line = new StringBuilder("  ".repeat(depth)).append(rel.getRelTypeName());
    if (rel instanceof Calc calc && calc.getProgram().getCondition() != null) {
      line.append("; condition: ")
          .append(named(calc.getProgram().expandLocalRef(calc.getProgram().getCondition()), calc.getInput()));
    } else if (rel instanceof Filter filter) {
      line.append("; condition: ").append(named(filter.getCondition(), filter.getInput()));
    } else if (rel instanceof Values values) {
      line.append("; rows: ").append(values.getTuples().size());
    } else if (rel instanceof TableScan scan) {
      line.append("; table: ").append(String.join(".", scan.getTable().getQualifiedName()));
    }
    out.println(line);
    for (RelNode input : rel.getInputs()) {
      print(out, input, depth + 1);
    }
  }

  private static String named(RexNode condition, RelNode input) {
    List<String> names = input.getRowType().getFieldNames();
    Matcher m = inputRef.matcher(condition.toString());
    StringBuilder sb = new StringBuilder();
    while (m.find()) {
      int i = Integer.parseInt(m.group(1));
      m.appendReplacement(sb, Matcher.quoteReplacement(i < names.size() ? names.get(i) : m.group()));
    }
    return m.appendTail(sb).toString();
  }

  private static List<String> splitStatements(String sql) {
    List<String> out = new ArrayList<>();
    for (String part : sql.split(";\\s*\\n")) {
      String s = part.strip();
      if (s.endsWith(";")) {
        s = s.substring(0, s.length() - 1);
      }
      if (!s.isEmpty() && !s.lines().allMatch(l -> l.strip().startsWith("--"))) {
        out.add(s);
      }
    }
    return out;
  }
}
