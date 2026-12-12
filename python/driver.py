"""Plans and runs queries on Hyper, MongoDB, and Elasticsearch for delphi,
and decides them with the reference procedures in reference.py.

    python driver.py <hyper|mongodb|elasticsearch|reference> <endpoint> <dir>

Standard input holds the setup, a line "@@QUERIES", and then one query per
line. For each query it prints the plan, then sections each opened by a line:
"@@RULES" (the procedures that decided it, for the reference), "@@ROWS" (the
result, columns joined by "|"),
"@@READ" (the work done, when the engine counts it), "@@EMPTY" (present when
the engine proved the result empty), and "@@END". A failed query prints
"@@ERROR <message>" and "@@END".

Setup is SQL for Hyper. For MongoDB it is Python with `db` bound to the
database, and for Elasticsearch it is Python with `es(method, path, body)`
bound to the node; neither has a way to write rows in SQL. Queries are
SQL as well: each MongoDB query must be `SELECT count(*) FROM t WHERE ...`, and
the WHERE clause is translated term for term into a find filter, with no
simplification, so the server sees the predicate as written.
"""

import json
import os
import sys
import urllib.error
import urllib.request

import sqlglot
from sqlglot import exp

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
import oracle
import reference


class QueryError(Exception):
  pass


def split_statements(sql):
  out = []
  for part in sql.replace("\r", "").split(";\n"):
    lines = [l for l in part.strip().splitlines() if not l.strip().startswith("--")]
    statement = "\n".join(lines).strip().rstrip(";")
    if statement:
      out.append(statement)
  return out


def hyper(endpoint, directory):
  """Hyper through tableauhyperapi, with usage data sent nowhere."""
  from tableauhyperapi import Connection, CreateMode, HyperProcess, Telemetry
  process = HyperProcess(telemetry=Telemetry.DO_NOT_SEND_USAGE_DATA_TO_TABLEAU, parameters={"log_dir": directory})
  conn = Connection(process.endpoint, directory + "/t.hyper", CreateMode.CREATE_AND_REPLACE)

  def setup(text):
    for statement in split_statements(text):
      conn.execute_command(statement)

  def explain_json(options, query):
    rows = conn.execute_list_query("EXPLAIN (" + options + ") " + query)
    return json.loads("\n".join(r[0] for r in rows))

  def run(query):
    lines, scans = [], [0]

    def walk(node, depth):
      operator = node.get("operator", "?")
      if node.get("type"):
        operator += " " + node["type"]
      if operator.startswith("scan"):
        scans[0] += 1
      parts = [operator]
      for r in node.get("restrictions", []):
        parts.append("restriction: " + r.get("sql", json.dumps(r)))
      for key in ("residual", "condition"):
        if node.get(key):
          parts.append(key + ": " + node[key].get("sql", json.dumps(node[key])))
      if operator == "table-construction":
        parts.append("rows: %d" % len(node.get("values", [])))
      lines.append("  " * depth + "; ".join(parts))
      for child in node.get("inputs", []):
        walk(child, depth + 1)

    walk(explain_json("FORMAT JSON", query), 0)

    def processed(node):
      own = node.get("statistics", {}).get("processed-rows", 0) if node.get("operator") == "scan" else 0
      return own + sum(processed(child) for child in node.get("inputs", []))

    read = processed(explain_json("EXPAND_VIEWS TRUE, ANALYZE, FORMAT JSON", query)["tree"])
    rows = ["|".join(str(v) for v in r) for r in conn.execute_list_query(query)]
    return lines, [], rows, read, scans[0] == 0

  def close():
    conn.close()
    process.close()

  return setup, run, close


def elastic_booleans(query):
  """query with each bare boolean column written `c = true`, the form
  Elasticsearch SQL accepts for a boolean condition."""
  tree = sqlglot.parse_one(query)
  where = tree.args.get("where")
  if where is None:
    return query
  for c in [c for c in where.find_all(exp.Column) if reference.bare_boolean(c)]:
    c.replace(exp.EQ(this=c.copy(), expression=exp.true()))
  return tree.sql()


MONGO_COMPARE = {"EQ": "$eq", "NEQ": "$ne", "GT": "$gt", "GTE": "$gte", "LT": "$lt", "LTE": "$lte"}
MONGO_FLIPPED = {"$eq": "$eq", "$ne": "$ne", "$gt": "$lt", "$gte": "$lte", "$lt": "$gt", "$lte": "$gte"}
MONGO_ARITHMETIC = {"Add": "$add", "Sub": "$subtract", "Mul": "$multiply", "Div": "$divide", "Mod": "$mod"}


def mongo_field(column):
  # MongoDB keeps the primary key in _id.
  return "_id" if column.name == "id" else column.name


def mongo_literal(node):
  if isinstance(node, exp.Neg):
    return -mongo_literal(node.this)
  if isinstance(node, exp.Boolean):
    return node.this
  if isinstance(node, exp.Null):
    return None
  if not isinstance(node, exp.Literal):
    raise QueryError("cannot translate %s to MongoDB" % node.sql())
  if node.is_string:
    return node.this
  return float(node.this) if "." in node.this else int(node.this)


def mongo_value(node):
  """An aggregation expression, for terms a find operator cannot hold."""
  if isinstance(node, exp.Paren):
    return mongo_value(node.this)
  if isinstance(node, exp.Column):
    return "$" + mongo_field(node)
  kind = type(node).__name__
  if kind in MONGO_ARITHMETIC:
    return {MONGO_ARITHMETIC[kind]: [mongo_value(node.this), mongo_value(node.expression)]}
  if isinstance(node, (exp.Lower, exp.Upper)):
    return {"$toLower" if isinstance(node, exp.Lower) else "$toUpper": mongo_value(node.this)}
  if kind in MONGO_COMPARE or isinstance(node, (exp.And, exp.Or, exp.Not)):
    return {"$expr": mongo_filter(node)}
  return mongo_literal(node)


def flatten(node, kind):
  if isinstance(node, kind):
    return flatten(node.this, kind) + flatten(node.expression, kind)
  if isinstance(node, exp.Paren) and isinstance(node.this, kind):
    return flatten(node.this, kind)
  return [node]


def mongo_filter(node, positive=True):
  """Translates a SQL predicate into a find filter that matches the rows where
  it is TRUE. MongoDB's operators are two-valued, so NOT is pushed down to the
  leaves, and a leaf matches only documents whose fields are not null, as a
  SQL comparison does."""
  if isinstance(node, exp.Paren):
    return mongo_filter(node.this, positive)
  if isinstance(node, exp.Not):
    return mongo_filter(node.this, not positive)
  if isinstance(node, (exp.And, exp.Or)):
    kind = "$and" if isinstance(node, exp.And) == positive else "$or"
    return {kind: [mongo_filter(n, positive) for n in flatten(node, type(node))]}
  if isinstance(node, exp.Is):
    leaf = mongo_leaf(node)
    return leaf if positive else {"$nor": [leaf]}
  if isinstance(node, exp.Boolean):
    return {"$alwaysTrue" if node.this == positive else "$alwaysFalse": 1}
  if node.find(exp.Null):
    # A comparison with NULL is never TRUE; x IN (1, NULL) is TRUE only for 1.
    if positive and isinstance(node, exp.In):
      node = node.copy()
      node.set("expressions", [v for v in node.expressions if not isinstance(v, exp.Null)])
    else:
      # Folding it here would make the decision for MongoDB.
      raise QueryError("no MongoDB filter keeps SQL's meaning of %s" % node.sql())
  leaf = mongo_leaf(node)
  # A plain $eq, $gt, $in, or $regex already skips null fields, but $ne, $nor,
  # and $expr (where null sorts below every number) match them.
  if positive and "$expr" not in leaf and not isinstance(node, exp.NEQ):
    return leaf
  guards = [{f: {"$ne": None}} for f in sorted({mongo_field(c) for c in node.find_all(exp.Column)})]
  return {"$and": [leaf if positive else {"$nor": [leaf]}] + guards}


def mongo_leaf(node):
  if isinstance(node, exp.Column):
    return {mongo_field(node): True}
  kind = type(node).__name__
  if kind in MONGO_COMPARE:
    op, left, right = MONGO_COMPARE[kind], node.this, node.expression
    if isinstance(right, exp.Column) and not isinstance(left, exp.Column):
      op, left, right = MONGO_FLIPPED[op], right, left
    if isinstance(left, exp.Column) and isinstance(right, (exp.Literal, exp.Neg, exp.Boolean)):
      return {mongo_field(left): {op: mongo_literal(right)}}
    return {"$expr": {op: [mongo_value(left), mongo_value(right)]}}
  if isinstance(node, exp.In) and isinstance(node.this, exp.Column):
    return {mongo_field(node.this): {"$in": [mongo_literal(v) for v in node.expressions]}}
  if isinstance(node, exp.Like) and isinstance(node.this, exp.Column):
    return {mongo_field(node.this): {"$regex": "^" + reference.like_regex(mongo_literal(node.expression)) + "$"}}
  if isinstance(node, exp.Is) and isinstance(node.this, exp.Column) and isinstance(node.expression, exp.Null):
    return {mongo_field(node.this): None}
  if isinstance(node, exp.Between) and isinstance(node.this, exp.Column):
    return {mongo_field(node.this): {"$gte": mongo_literal(node.args["low"]), "$lte": mongo_literal(node.args["high"])}}
  raise QueryError("cannot translate %s to MongoDB" % node.sql())


def sql_to_mongo(query):
  tree = sqlglot.parse_one(query)
  shape = tree.copy()
  shape.set("where", None)
  if shape.sql().lower() != "select count(*) from t":
    raise QueryError("MongoDB takes only SELECT count(*) FROM t WHERE ...")
  where = tree.args.get("where")
  return mongo_filter(where.this) if where else {}


def mongodb(endpoint, directory):
  """MongoDB through pymongo: the plan is the normalized filter and the
  winning plan's stages; the work is documents examined."""
  from bson.json_util import dumps
  from pymongo import MongoClient
  client = MongoClient(endpoint, serverSelectionTimeoutMS=60000)
  db = client.p

  def setup(text):
    exec(text, {"db": db})

  def run(query):
    query_filter = sql_to_mongo(query)
    explained = db.command("explain", {"find": "t", "filter": query_filter}, verbosity="executionStats")
    planner = explained["queryPlanner"]
    lines = ["filter: " + dumps(query_filter), "parsed: " + dumps(planner["parsedQuery"])]
    empty = [False]

    def walk(stage, depth):
      parts = [stage.get("stage", "?")]
      for key in ("indexName", "type"):
        if key in stage:
          parts.append("%s: %s" % (key, stage[key]))
      if "indexBounds" in stage:
        parts.append("bounds: " + dumps(stage["indexBounds"]))
        # A field with no intervals means the bounds intersect to nothing.
        empty[0] = empty[0] or any(not v for v in stage["indexBounds"].values())
      if "filter" in stage:
        parts.append("filter: " + dumps(stage["filter"]))
      empty[0] = empty[0] or stage.get("stage") == "EOF"
      lines.append("  " * depth + "; ".join(parts))
      for child in ([stage["inputStage"]] if "inputStage" in stage else []) + stage.get("inputStages", []):
        walk(child, depth + 1)

    walk(planner["winningPlan"], 0)
    read = explained["executionStats"]["totalDocsExamined"]
    return lines, [], [str(db.t.count_documents(query_filter))], read, empty[0]

  return setup, run, client.close


def elasticsearch(endpoint, directory):
  """Elasticsearch SQL: the plan is the query DSL that SQL translates to and
  the Lucene query it rewrites to; the work is documents the top-level query
  iterated over."""

  def request(method, path, body=None):
    data, headers = None, {}
    if body is not None:
      ndjson = isinstance(body, str)
      data = (body if ndjson else json.dumps(body)).encode()
      headers["Content-Type"] = "application/x-ndjson" if ndjson else "application/json"
    req = urllib.request.Request(endpoint + path, data=data, method=method, headers=headers)
    try:
      with urllib.request.urlopen(req) as r:
        return json.loads(r.read())
    except urllib.error.HTTPError as e:
      raise QueryError(json.loads(e.read()).get("error", {}).get("reason", str(e)))

  def setup(text):
    exec(text, {"es": request, "json": json})

  def run(query):
    query = elastic_booleans(query)
    rows = ["|".join(str(v) for v in r) for r in request("POST", "/_sql?format=json", {"query": query})["rows"]]
    try:
      dsl = request("POST", "/_sql/translate", {"query": query})
    except QueryError as e:
      # SQL folds a predicate it proves false and then has no query to send.
      if "evaluates to FALSE" in str(e):
        return ["SQL: WHERE folded to FALSE; no search sent"], [], rows, 0, True
      raise
    search = dsl.get("query", {"match_all": {}})
    lines = ["dsl: " + json.dumps(dsl.get("query", {}), separators=(",", ":"))]
    valid = request("POST", "/t/_validate/query?rewrite=true", {"query": search})
    lucene = valid["explanations"][0].get("explanation", "") if valid.get("explanations") else ""
    lines.append("lucene: " + lucene)
    # With size 0 Lucene can answer a count from index statistics without
    # visiting documents; asking for one hit makes it iterate every match.
    profile = request("POST", "/t/_search", {"size": 1, "track_total_hits": True, "profile": True, "query": search})
    read = 0
    for shard in profile["profile"]["shards"]:
      for s in shard["searches"]:
        for top in s["query"]:
          read += top["breakdown"].get("next_doc_count", 0) + top["breakdown"].get("advance_count", 0)
    return lines, [], rows, read, "MatchNoDocsQuery" in lucene

  return setup, run, lambda: None


def decide(endpoint, directory):
  """reference.py's procedures, which decide the predicate without data, or
  oracle.py's Z3: `online` counts theory checks as work, `oracle` counts none.
  `tree` decides nothing: its plan is one line, the literal tree as JSON, for
  the Go port in reference/."""
  declared = [None]

  def setup(text):
    declared[0] = reference.schema(text)

  def run(query):
    if endpoint == "tree":
      return [json.dumps(reference.tree(query, declared[0]))], [], None, None, False
    if endpoint == "online":
      lines, used, checks, unsat = reference.online(query, declared[0])
    else:
      lines, used, checks, unsat = oracle.oracle(query, declared[0])
    return lines, used, None, checks if used else None, unsat

  return setup, run, lambda: None


ENGINES = {"hyper": hyper, "mongodb": mongodb, "elasticsearch": elasticsearch, "reference": decide}


def main():
  name, endpoint, directory = sys.argv[1:4]
  out = sys.stdout
  setup = []
  for line in sys.stdin:
    if line.rstrip("\n") == "@@QUERIES":
      break
    setup.append(line)
  setup_engine, run, close = ENGINES[name](endpoint, directory)
  try:
    setup_engine("".join(setup))
    for line in sys.stdin:
      query = line.strip()
      if not query:
        continue
      try:
        lines, rules, rows, read, empty = run(query)
        out.write("".join(l + "\n" for l in lines))
        out.write("@@RULES\n" + "".join(r + "\n" for r in rules))
        if rows is not None:
          out.write("@@ROWS\n" + "".join(r + "\n" for r in rows))
        if read is not None:
          out.write("@@READ\n%d\n" % read)
        if empty:
          out.write("@@EMPTY\n")
      except Exception as e:
        out.write("@@ERROR %s\n" % str(e).replace("\n", " ")[:500])
      out.write("@@END\n")
      out.flush()
  finally:
    close()


if __name__ == "__main__":
  # Predicates of thousands of atoms recurse deeply in sqlglot, so run on a
  # thread with a large stack.
  import threading
  sys.setrecursionlimit(100000)
  threading.stack_size(512 * 1024 * 1024)
  thread = threading.Thread(target=main)
  thread.start()
  thread.join()
