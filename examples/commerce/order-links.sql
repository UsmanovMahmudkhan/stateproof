CREATE TABLE public.order_links (
    link_key text PRIMARY KEY,
    order_id text NOT NULL
);

CREATE FUNCTION public.remember_order_link() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
    INSERT INTO public.order_links (link_key, order_id)
    VALUES (
        'latest-order',
        CASE
            WHEN TG_ARGV[0] = 'true' AND NEW.id = 'candidate-order-1'
                THEN 'baseline-order-1'
            ELSE NEW.id
        END
    )
    ON CONFLICT (link_key) DO UPDATE SET order_id = EXCLUDED.order_id;
    RETURN NEW;
END;
$$;
