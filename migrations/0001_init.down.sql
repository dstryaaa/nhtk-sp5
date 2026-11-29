DROP TRIGGER IF EXISTS trg_tasks_touch ON tasks;
DROP FUNCTION IF EXISTS touch_updated_at();
DROP TABLE IF EXISTS tasks;