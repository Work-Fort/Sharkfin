-- SPDX-License-Identifier: Apache-2.0
-- What the index of message search is on. The index only preselects: the server
-- compares the words itself (domain.SearchTokens). It is made while the server
-- runs, by Store.IndexMessages, as that takes long with many messages.

-- +goose Up
-- message_search_vector returns the words of a text. The parser of to_tsvector
-- alone would keep "example.com/a" or "wi_12ab" whole, and what it takes for a
-- letter depends on the locale of the database. So this makes a text of only
-- a-z, 0-9 and spaces first, in a way that depends on nothing else:
--
--   * Letters of the most used scripts are kept, in lowercase, as the octal
--     digits of their UTF-8 bytes. All others separate, like punctuation. That
--     can find too much, but never too little, as a query is cut the same way.
--   * A tsvector can't be larger than 1 MB, and storing a message must never
--     fail. Long texts get the one word "searchall", which every query looks for.
-- +goose StatementBegin
CREATE FUNCTION message_search_vector(body TEXT) RETURNS tsvector
LANGUAGE plpgsql IMMUTABLE STRICT PARALLEL SAFE COST 1000 AS $$
DECLARE
    t TEXT := body;
BEGIN
    IF octet_length(t) > 500000 THEN
        RETURN 'searchall'::tsvector;
    END IF;
    IF octet_length(t) <> length(t) THEN
        t := normalize(t, NFC);
        IF t COLLATE "C" ~ '[\u00C0-\u00DE\u0100-\u017E\u0386-\u03AB\u03F4\u0400-\u042F\u0460-\u052F\u1E9E]' THEN
            t := translate(t,
                'ÀÁÂÃÄÅÆÇÈÉÊËÌÍÎÏÐÑÒÓÔÕÖØÙÚÛÜÝÞĀĂĄĆĈĊČĎĐĒĔĖĘĚĜĞĠĢĤĦĨĪĬĮİĲĴĶĹĻĽĿŁŃŅŇŊŌŎŐŒŔŖŘŚŜŞŠŢŤŦŨŪŬŮŰŲŴŶŸŹŻŽΌΎΏΑΒΓΔΕΖΗΘΙΚΛΜΝΞΟΠΡΣΤΥΦΧΨΩΪΫϴЀЁЂЃЄЅІЇЈЉЊЋЌЍЎЏАБВГДЕЖЗИЙКЛМНОПРСТУФХЦЧШЩЪЫЬЭЮЯҊҌҎҐҒҔҖҘҚҜҞҠҢҤҦҨҪҬҮҰҲҴҶҸҺҼҾӀӁӃӅӇӉӋӍӐӒӔӖӘӚӜӞӠӢӤӦӨӪӬӮӰӲӴӶӸӺӼӾԀԂԄԆԈԊԌԎԐԒԔԖԘԚԜԞԠԢԤԦԨԪԬԮẞΩKÅ',
                'àáâãäåæçèéêëìíîïðñòóôõöøùúûüýþāăąćĉċčďđēĕėęěĝğġģĥħĩīĭįiĳĵķĺļľŀłńņňŋōŏőœŕŗřśŝşšţťŧũūŭůűųŵŷÿźżžόύώαβγδεζηθικλμνξοπρστυφχψωϊϋθѐёђѓєѕіїјљњћќѝўџабвгдежзийклмнопрстуфхцчшщъыьэюяҋҍҏґғҕҗҙқҝҟҡңҥҧҩҫҭүұҳҵҷҹһҽҿӏӂӄӆӈӊӌӎӑӓӕӗәӛӝӟӡӣӥӧөӫӭӯӱӳӵӷӹӻӽӿԁԃԅԇԉԋԍԏԑԓԕԗԙԛԝԟԡԣԥԧԩԫԭԯßωkå');
        END IF;
        t := regexp_replace(lower(t COLLATE "C") COLLATE "C", '[^a-z0-9\u00DF-\u00F6\u00F8-\u017F\u03B1-\u03CE\u0430-\u045F\u048A-\u052F\u05D0-\u05EA\u0621-\u063A\u0641-\u064A\u3041-\u3096\u30A1-\u30FA\u3400-\u4DBF\u4E00-\u9FFF\uAC00-\uD7A3]+', ' ', 'g');
        t := replace(encode(convert_to(t, 'UTF8'), 'escape'), '\', '');
    ELSE
        t := regexp_replace(lower(t COLLATE "C") COLLATE "C", '[^a-z0-9]+', ' ', 'g');
    END IF;
    IF octet_length(t) > 500000 THEN
        RETURN 'searchall'::tsvector;
    END IF;
    RETURN to_tsvector('pg_catalog.simple'::regconfig, t);
END $$;
-- +goose StatementEnd

-- +goose Down
DROP INDEX IF EXISTS idx_messages_search;
DROP FUNCTION message_search_vector(TEXT);
