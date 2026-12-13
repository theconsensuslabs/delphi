CREATE INDEX t_x ON t (x);
CREATE INDEX t_p ON t (p);
ANALYZE t;
ALTER DATABASE postgres SET constraint_exclusion = on;
