# ADR-004 — Divergencias declaradas del validador de HL7

**Estado:** Propuesto. Pasa a Aceptado cuando CI corra su verificación.
**Fecha:** 18-10-2026 · **Plan:** `docs/plans/001c-validez-hl7.md` §3.6

## Contexto

El 001c juzga la validez de los recursos generados con `validator_cli`, que es la referencia de la carta §10. La medición encontró **defectos del propio validador**, que no son defectos de las instancias (plan §1.3 y anexo A):

- un mensaje sin formatear (`… could be supported? (url = {0})`);
- un `NullPointerException` dentro de la evaluación de un constraint (`rng-2`, `ratrng-2`);
- dos abortos que cortan toda la corrida (el `java.lang.Error` en `fetchResourceVersions` y el NPE `errList`).

El principio 10 prohíbe los workarounds de librerías: un defecto de otro se reporta y no se rodea. Pero contar esos issues como «la instancia es inválida», o como «es válida», sería afirmar algo que la referencia no dijo.

## Decisión

1. **Conformidad y completitud son cosas distintas.**
   - Una instancia es **inválida** si tiene al menos un error que no explica una divergencia declarada.
   - Es **válida** si no tiene ninguno.
   - Queda **sin veredicto** si el validador lanzó cualquier excepción mientras la juzgaba, aunque haya seguido.
   - La **completitud** es un atributo aparte: se marca cuando algún issue coincide con una divergencia. Una instancia válida con la completitud marcada se reporta aparte y no cuenta como «válida» en la cobertura.
   - En una instancia sin veredicto, la completitud marcada dice que una divergencia declarada explica la excepción (plan 001d). La instancia sigue sin veredicto: la divergencia solo dice que el aborto es un defecto declarado del validador, no de la instancia.
2. **Una divergencia nunca suprime un error real ni reemplaza una regla FHIR.** Solo explica *ese* issue. Si la instancia tiene otro error, sigue siendo inválida. Es la misma regla de mutator `verdict.Declare` («a divergence never changes a verdict on gofhir»). De mutator se toma el concepto, no la estructura, porque la suya está atada a los operadores de mutación.
3. **Forma de una divergencia**, versionada en `testdata/hl7/divergences.json`:
   - `messageId`: el message-id exacto del validador, o vacío si el issue no trae uno;
   - `exception`: si es `true`, la divergencia explica la excepción que abortó el juicio, y `pattern` es sobre el texto de la excepción. Una excepción no tiene message-id, así que `messageId` va vacío. Una divergencia de excepción nunca explica un issue, y una de issue nunca explica una excepción (plan 001d);
   - `pattern`: una expresión regular anclada (`^…$`) sobre el texto del issue o de la excepción, nunca un «contiene»;
   - `reason`: qué hace el validador y por qué es un defecto suyo, con la sección de la especificación;
   - `repro`: la ruta de una entrada mínima versionada que lo reproduce;
   - `issue`: el borrador (anexo A del plan) o la URL, una vez publicado.
   - `fhirVersions`: las versiones FHIR en que el `repro` la reproduce. Solo en ellas se aplica, y `make hl7` exige que el `repro` la reproduzca en esas y en ninguna otra (con validator_cli 7.0.2, el NPE de `rng-2` ocurre en R4 y R4B, no en R5).

   Una divergencia sin `repro`, sin `reason` o sin `fhirVersions` no se carga: el test falla.
4. **Cada divergencia es una pérdida conocida** (principio 10.3), con su test. Cuando el validador la corrige, la divergencia deja de coincidir: el test lo detecta y se borra.
5. **Las divergencias que se aplicaron son parte del veredicto:** la cabecera de cada archivo de veredictos lleva su hash (`Policy`). Si cambian, `make check-hl7` falla hasta correr `make hl7`.

## Consecuencias

- La cifra «validada sin terminología» no incluye las instancias con la completitud marcada. Es conservadora.
- La lista crece solo con evidencia: una entrada reducida y un issue redactado, nunca con un patrón que cubra mensajes no estudiados.

## Verificación

- `TestJudgeFixture` (`internal/hl7`) recorre el fixture de clases, `internal/hl7/testdata/judge-fixture.json`. Tiene una instancia por cada combinación de clases, y la clase esperada está escrita a mano.
- `TestLoadDivergencesRejects` (`internal/hl7`) comprueba que no se carga una divergencia sin `reason` ni `repro`, ni una con el patrón sin anclar, ni una de excepción con `messageId`.
- El fixture de clases tiene casos de excepción: explicada, explicada con un error real, sin explicar, una divergencia de excepción ante un issue con el mismo texto y una de issue ante una excepción. `TestReadVerdictsAcceptsExplainedNoVerdict` y `TestPolicyHashSeesExceptionFlag` cubren la lectura y la política. Mutaciones D38 a D43 del plan 001d.
- Mutaciones (plan §3.10): una divergencia que suprime un error real; una excepción que no deja la instancia sin veredicto; un patrón sin anclar.
- `make hl7` valida cada `repro` de `divergences.json`, que tiene que seguir produciendo el issue declarado. Si deja de producirlo, falla y avisa que hay que borrar la divergencia.
