-- A team tree that closed into a loop before concurrent moves were serialised
-- (f9b3088) still has it: every team in the loop is silently the manager of
-- every other. Each loop is broken once, at its oldest member (earliest
-- created_at, then smallest id), which becomes a top-level team.
--
-- Only live teams are looked at, and a tree with no loop changes no row, so
-- running this again finds nothing to do.
WITH RECURSIVE walk(start_id, cur_id) AS (
    -- UNION, not UNION ALL: a walk that reaches a loop stops once it has seen
    -- every team in it, so the recursion always ends.
    SELECT id, parent_id FROM teams WHERE deleted_at IS NULL AND parent_id IS NOT NULL
    UNION
    SELECT w.start_id, t.parent_id
    FROM walk w
    JOIN teams t ON t.id = w.cur_id AND t.deleted_at IS NULL
    WHERE t.parent_id IS NOT NULL
),
in_loop AS (
    -- A team is in a loop when walking up from it comes back to it.
    SELECT t.id, t.created_at
    FROM teams t
    JOIN walk w ON w.start_id = t.id AND w.cur_id = t.id
),
oldest AS (
    -- Within a loop every member reaches every other, so a member is the
    -- loop's oldest when no member it reaches is older.
    SELECT m.id
    FROM in_loop m
    WHERE NOT EXISTS (
        SELECT 1
        FROM walk w
        JOIN in_loop o ON o.id = w.cur_id
        WHERE w.start_id = m.id
          AND (o.created_at, o.id) < (m.created_at, m.id)
    )
)
UPDATE teams SET parent_id = NULL, updated_at = NOW()
WHERE id IN (SELECT id FROM oldest);
