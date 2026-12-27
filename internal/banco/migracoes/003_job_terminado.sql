-- A limpeza diária procura jobs por data de término; sem índice, lia a tabela inteira.
CREATE INDEX job_terminado ON job (terminado_em) WHERE terminado_em IS NOT NULL;
