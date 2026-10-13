-- 0019_job_steps.sql
--
-- What a job did, a line at a time, written as it happens: "Planning Day 3",
-- "Looked up 6 weeks of Leg Press". generated_days is written when a day ends;
-- these are what the app shows while it runs. The words are made by code from
-- the agent's tool calls, never by the model. n counts from 1 within a job's
-- day, so a day reads in the order it happened.

BEGIN;

CREATE TABLE job_steps (
    job_id  text NOT NULL REFERENCES jobs (id),
    day     int  NOT NULL,
    n       int  NOT NULL,
    at      timestamptz NOT NULL DEFAULT now(),
    text    text NOT NULL,
    PRIMARY KEY (job_id, day, n)
);

COMMIT;
