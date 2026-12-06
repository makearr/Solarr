-- job_by_state_page (state, updated_at DESC, id DESC) serves every lookup job_by_state did; one index less per job write.
DROP INDEX job_by_state;
